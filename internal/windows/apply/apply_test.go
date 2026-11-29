//go:build windows

package apply

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

type fakeEnv struct {
	applied []string
	removed []string
	prev    []string
	failOn  string
}

func (f *fakeEnv) Apply(profile model.EnvProfile, previous []string) (winsys.ApplyReport, error) {
	if f.failOn == "apply" {
		return winsys.ApplyReport{}, errors.New("registry boom")
	}
	f.prev = append([]string(nil), previous...)
	f.applied = nil
	for _, v := range profile.Variables {
		if v.IsSecret || !v.IsEnabled {
			return winsys.ApplyReport{}, errors.New("nonpublic variable reached EnvWriter")
		}
	}
	for _, v := range profile.EnabledVariables() {
		f.applied = append(f.applied, v.TrimmedKey())
		if f.failOn == "partial" {
			return winsys.ApplyReport{Applied: f.applied}, errors.New("next write failed")
		}
	}
	return winsys.ApplyReport{Applied: f.applied}, nil
}

func (f *fakeEnv) Remove(names []string) ([]string, error) {
	if f.failOn == "remove" {
		return nil, errors.New("registry boom")
	}
	f.removed = append(f.removed, names...)
	return names, nil
}

func (f *fakeEnv) RollbackUntracked(winsys.ApplyReport) error { return nil }

func newService(t *testing.T) (*Service, *fakeEnv) {
	t.Helper()
	dir := t.TempDir()
	store := &vault.Store{Path: filepath.Join(dir, "vault.envbox"), Provider: &vault.MemoryProvider{ID: "k"}}
	payload := model.EmptyVaultPayload(model.Now())
	payload.Profiles = []model.EnvProfile{
		{
			ID: "AAAAAAAA-0000-4000-8000-000000000001", Name: "工作",
			Variables: []model.EnvVariable{
				{ID: "a", Key: "API_TOKEN", Value: "v1", IsEnabled: true, IsSecret: true},
				{ID: "b", Key: "REGION", Value: "cn", IsEnabled: true},
			},
		},
		{ID: "BBBBBBBB-0000-4000-8000-000000000002", Name: "个人", Variables: []model.EnvVariable{
			{ID: "c", Key: "LOCALE", Value: "zh-CN", IsEnabled: true},
		}},
	}
	if err := store.Save(payload); err != nil {
		t.Fatal(err)
	}
	env := &fakeEnv{}
	return &Service{Store: store, Env: env, Broadcast: func() error { return nil }, Shell: &shell.Integration{Dir: dir, ProfilePath: filepath.Join(dir, "profile.ps1")}}, env
}

func TestActivateRecordsState(t *testing.T) {
	service, env := newService(t)
	report, err := service.Activate("工作")
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if !reflect.DeepEqual(report.Applied, []string{"REGION"}) || report.Generation == "" {
		t.Fatalf("unexpected report %+v", report)
	}

	payload, err := service.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if payload.ActiveProfileID == nil || *payload.ActiveProfileID != "AAAAAAAA-0000-4000-8000-000000000001" {
		t.Fatalf("active profile not recorded: %+v", payload.ActiveProfileID)
	}
	if !reflect.DeepEqual(payload.AppliedKeys, []string{"REGION"}) {
		t.Fatalf("applied keys not recorded: %v", payload.AppliedKeys)
	}

	// Switching profiles must tell the writer what was previously applied so the
	// registry can prune stale keys.
	if _, err := service.Activate("个人"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(env.prev, []string{"REGION"}) {
		t.Fatalf("previous keys not forwarded: %v", env.prev)
	}
}

func seedLegacyActivation(t *testing.T, s *Service) {
	t.Helper()
	p, err := s.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	p.ActiveProfileID = &p.Profiles[0].ID
	p.AppliedKeys = []string{"aPi_ToKeN", "REMOVED_FROM_PROFILE"}
	f := "legacy-fingerprint"
	p.AppliedFingerprint = &f
	if err := s.Store.Save(p); err != nil {
		t.Fatal(err)
	}
}

func TestReactivateCleansLegacyTrackedKeysAndSnapshot(t *testing.T) {
	s, env := newService(t)
	seedLegacyActivation(t, s)
	file := filepath.Join(s.Shell.Dir, "active.ps1")
	if err := os.WriteFile(file, []byte("legacy fictional value"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.Activate("")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(env.prev, []string{"aPi_ToKeN", "REMOVED_FROM_PROFILE"}) || !reflect.DeepEqual(r.Applied, []string{"REGION"}) {
		t.Fatal("incorrect ownership set passed to registry")
	}
	b, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(b), "legacy fictional value") || strings.Contains(string(b), "API_TOKEN") {
		t.Fatal("old or secret assignment remains")
	}
	p, err := s.Store.Load()
	if err != nil || !reflect.DeepEqual(p.AppliedKeys, []string{"REGION"}) || p.Profiles[0].Variables[0].Value != "v1" {
		t.Fatal("new public ownership or vaulted secret was lost")
	}
}

func TestPartialRegistryWriteTracksConfirmedKeys(t *testing.T) {
	s, env := newService(t)
	seedLegacyActivation(t, s)
	env.failOn = "partial"
	report, err := s.Activate("个人")
	if err == nil || report.Generation != "" {
		t.Fatal("partial activation claimed success")
	}
	p, err := s.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if p.ActiveProfileID == nil || *p.ActiveProfileID != p.Profiles[0].ID || p.AppliedFingerprint != nil || !reflect.DeepEqual(p.AppliedKeys, []string{"aPi_ToKeN", "REMOVED_FROM_PROFILE", "LOCALE"}) {
		t.Fatal("interrupted apply lost ownership or published new state")
	}
}

func TestCleanupFailureRetainsLegacyOwnership(t *testing.T) {
	for _, step := range []string{"activate-snapshot", "deactivate-snapshot", "registry-cleanup"} {
		t.Run(step, func(t *testing.T) {
			s, env := newService(t)
			seedLegacyActivation(t, s)
			file := filepath.Join(s.Shell.Dir, "active.ps1")
			if step == "registry-cleanup" {
				env.failOn = "apply"
			} else {
				// Neither replacement nor cleanup of this non-empty directory can succeed.
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(file, "keep"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			var r *Report
			var err error
			if step == "deactivate-snapshot" {
				r, err = s.Deactivate()
			} else {
				r, err = s.Activate("")
			}
			if err == nil || (r != nil && r.Generation != "") {
				t.Fatal("cleanup failure reported as success")
			}
			p, err := s.Store.Load()
			if err != nil || p.ActiveProfileID == nil || !reflect.DeepEqual(p.AppliedKeys, []string{"aPi_ToKeN", "REMOVED_FROM_PROFILE"}) || *p.AppliedFingerprint != "legacy-fingerprint" {
				t.Fatal("cleanup failure lost ownership for retry")
			}
			if step == "deactivate-snapshot" && !reflect.DeepEqual(env.removed, p.AppliedKeys) {
				t.Fatal("snapshot error skipped registry cleanup")
			}
			if step == "registry-cleanup" {
				if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("staged snapshot survived failed activation")
				}
			}
		})
	}
}

func TestActivateRejectsUnknownProfile(t *testing.T) {
	service, _ := newService(t)
	if _, err := service.Activate("不存在的配置"); err == nil {
		t.Fatal("expected unknown profile to fail")
	}
}

func TestRegistryFailureLeavesVaultUntouched(t *testing.T) {
	service, env := newService(t)
	env.failOn = "apply"
	if _, err := service.Activate("工作"); err == nil {
		t.Fatal("expected failure")
	}
	payload, _ := service.Store.Load()
	if payload.ActiveProfileID != nil || len(payload.AppliedKeys) != 0 {
		t.Fatalf("vault must not record a failed activation: %+v", payload)
	}
}

func TestBroadcastFailureIsAWarningNotAnError(t *testing.T) {
	service, _ := newService(t)
	service.Broadcast = func() error { return errors.New("no explorer") }
	report, err := service.Activate("工作")
	if err != nil {
		t.Fatalf("broadcast failure must not abort: %v", err)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected a warning")
	}
}

func TestDeactivateClearsState(t *testing.T) {
	service, env := newService(t)
	if _, err := service.Activate("工作"); err != nil {
		t.Fatal(err)
	}
	report, err := service.Deactivate()
	if err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if len(report.Stale) != 1 || len(env.removed) != 1 {
		t.Fatalf("unexpected removals: %+v / %v", report.Stale, env.removed)
	}
	payload, _ := service.Store.Load()
	if payload.ActiveProfileID != nil || len(payload.AppliedKeys) != 0 || payload.AppliedFingerprint != nil {
		t.Fatalf("state not cleared: %+v", payload)
	}
}
