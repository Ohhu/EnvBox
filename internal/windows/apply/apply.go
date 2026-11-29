//go:build windows

// Package apply turns a stored profile into the live user environment.
//
// Replace the potentially legacy plaintext snapshot before publishing a new activation.
package apply

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ohhu/EnvBox/internal/core/apperr"
	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

// EnvWriter is the registry side; winsys.EnvStore implements it.
type EnvWriter interface {
	Apply(profile model.EnvProfile, previouslyApplied []string) (winsys.ApplyReport, error)
	Remove(names []string) ([]string, error)
	RollbackUntracked(winsys.ApplyReport) error
}

// Report is the outcome shown to the user.
type Report struct {
	Profile    string   `json:"profile"`
	Applied    []string `json:"applied"`
	Stale      []string `json:"stale"`
	Generation string   `json:"generation"`
	Warnings   []string `json:"warnings,omitempty"`
}

// Service wires the vault, the registry and the shell snapshot together.
type Service struct {
	Store     *vault.Store
	Env       EnvWriter
	Broadcast func() error
	Shell     *shell.Integration
}

// Activate applies the profile identified by id or name (case-insensitive).
func (s *Service) Activate(reference string) (*Report, error) {
	return s.withWriteLock(func(locked *Service) (*Report, error) { return locked.activate(reference) })
}

// Hold ownership across registry/snapshot writes and the corresponding vault commit.
func (s *Service) withWriteLock(action func(*Service) (*Report, error)) (*Report, error) {
	if s.Store == nil || s.Env == nil {
		return nil, errors.New("apply: 服务未初始化")
	}
	var report *Report
	err := s.Store.WithWriteLock(func(store *vault.Store) error {
		locked := *s
		locked.Store = store
		var err error
		report, err = action(&locked)
		return err
	})
	return report, err
}

func (s *Service) activate(reference string) (*Report, error) {
	payload, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	profile, err := findProfile(payload, reference)
	if err != nil {
		return nil, err
	}

	// Validate before touching the registry: a bad profile must not half-apply.
	if err := model.ValidateProfile(*profile); err != nil {
		return nil, err
	}
	// A failed switch may already have revoked old keys or overwritten shared ones.
	// Keep their owner, but durably mark it pending before touching either publication target.
	if payload.ActiveProfileID != nil && *payload.ActiveProfileID != profile.ID && payload.AppliedFingerprint != nil {
		payload.AppliedFingerprint = nil
		if err := s.Store.Save(payload); err != nil {
			return nil, fmt.Errorf("apply: 无法记录切换状态，未写入环境：%w", err)
		}
	}

	report := &Report{Profile: profile.Name}
	public := *profile
	public.Variables = profile.PublicVariables()
	if s.Shell != nil {
		if err := s.Shell.WriteActivation(public); err != nil {
			return report, fmt.Errorf("apply: 更新 PowerShell 快照失败：%w", err)
		}
	}
	applied, err := s.Env.Apply(public, payload.AppliedKeys)
	report.Applied, report.Stale, report.Warnings = applied.Applied, applied.Stale, applied.Warnings
	if err != nil {
		// A partial write must not orphan a newly managed name: it may be marked
		// sensitive on the next edit. Keep the old cleanup list, plus only names
		// the writer confirms it wrote. Never advance the active profile here.
		if len(applied.Applied) != 0 {
			known := make(map[string]bool, len(payload.AppliedKeys))
			for _, name := range payload.AppliedKeys {
				known[strings.ToUpper(name)] = true
			}
			for _, name := range applied.Applied {
				if upper := strings.ToUpper(name); !known[upper] {
					payload.AppliedKeys = append(payload.AppliedKeys, name)
					known[upper] = true
				}
			}
			payload.AppliedFingerprint = nil
			if saveErr := s.Store.Save(payload); saveErr != nil {
				err = errors.Join(err, fmt.Errorf("apply: 无法记录已写入变量：%w", saveErr), s.Env.RollbackUntracked(applied))
			}
		}
		// Do not publish a staged snapshot as though the profile was activated.
		if s.Shell != nil {
			if cleanup := s.Shell.RemoveActivation(); cleanup != nil {
				err = errors.Join(err, fmt.Errorf("apply: 删除 PowerShell 快照失败：%w", cleanup))
			}
		}
		return report, err
	}

	payload.ActiveProfileID = &profile.ID
	payload.AppliedKeys = applied.Applied
	fingerprint := profile.Fingerprint()
	payload.AppliedFingerprint = &fingerprint
	if err := s.Store.Save(payload); err != nil {
		// Old owned names can still be cleaned up from disk. Never leave a newly
		// published name or plaintext snapshot behind without a durable owner.
		undoErr := s.Env.RollbackUntracked(applied)
		var snapshotErr error
		if s.Shell != nil {
			snapshotErr = s.Shell.RemoveActivation()
		}
		return report, errors.Join(fmt.Errorf("apply: 未能记录激活状态：%w", err), undoErr, snapshotErr)
	}

	// Broadcast failures are not fatal: the registry is already correct and only
	// already-running processes miss the notification. The call is asynchronous
	// (SendNotifyMessageW returns immediately); the deadline only guards a wedged
	// call so activation cannot hang on it.
	if s.Broadcast != nil {
		if err := broadcastWithDeadline(s.Broadcast, BroadcastTimeout); err != nil {
			report.Warnings = append(report.Warnings, "未能通知已打开的程序："+apperr.User(err))
		}
	}

	report.Generation = fingerprint[:12]
	return report, nil
}

// Deactivate removes every variable the last activation wrote.
func (s *Service) Deactivate() (*Report, error) { return s.withWriteLock((*Service).deactivate) }

func (s *Service) deactivate() (*Report, error) {
	payload, err := s.Store.Load()
	if err != nil {
		return nil, err
	}

	report := &Report{}
	// Try both cleanup steps. If either fails, keep the old ownership record for
	// retry instead of claiming that the machine is clean.
	var snapErr error
	if s.Shell != nil {
		if err := s.Shell.RemoveActivation(); err != nil {
			snapErr = fmt.Errorf("apply: 删除 PowerShell 快照失败：%w", err)
		}
	}
	removed, err := s.Env.Remove(payload.AppliedKeys)
	report.Stale = removed
	if err = errors.Join(err, snapErr); err != nil {
		return report, err
	}
	if s.Broadcast != nil {
		if err := broadcastWithDeadline(s.Broadcast, BroadcastTimeout); err != nil {
			report.Warnings = append(report.Warnings, "未能通知已打开的程序："+apperr.User(err))
		}
	}

	payload.ActiveProfileID = nil
	payload.AppliedKeys = nil
	payload.AppliedFingerprint = nil
	if err := s.Store.Save(payload); err != nil {
		return report, fmt.Errorf("apply: 变量已移除，但清理激活状态失败：%w", err)
	}
	return report, nil
}

// BroadcastTimeout caps how long activation waits for WM_SETTINGCHANGE delivery.
const BroadcastTimeout = 5 * time.Second

// broadcastWithDeadline runs fn and gives up after d. The broadcast itself is
// asynchronous (SendNotifyMessageW), so the deadline only guards a wedged call:
// the registry is already updated and the caller must not hang on it.
func broadcastWithDeadline(fn func() error, d time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		return fmt.Errorf("等待送达超时（%s）", d)
	}
}

// findProfile resolves an id or name reference.
func findProfile(payload *model.VaultPayload, reference string) (*model.EnvProfile, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		if active := payload.ActiveProfile(); active != nil {
			return active, nil
		}
		return nil, errors.New("apply: 没有指定配置，且当前没有激活的配置")
	}
	for i := range payload.Profiles {
		if strings.EqualFold(payload.Profiles[i].ID, reference) {
			return &payload.Profiles[i], nil
		}
	}
	for i := range payload.Profiles {
		if strings.EqualFold(strings.TrimSpace(payload.Profiles[i].Name), reference) {
			return &payload.Profiles[i], nil
		}
	}
	return nil, fmt.Errorf("apply: 找不到配置 %q", reference)
}
