//go:build windows

package winsys

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/Ohhu/EnvBox/internal/core/buildinfo"
	"github.com/Ohhu/EnvBox/internal/core/model"
)

// EnvKeyPath is the per-user environment key. Machine-wide variables live under
// HKLM and are intentionally out of scope: writing them needs administrator rights.
const EnvKeyPath = `Environment`

// EnvEntry is one environment value with its registry type preserved.
type EnvEntry struct {
	Name     string
	Value    string
	Expanded string
	Type     uint32
}

// EnvStore reads and writes one environment registry key.
type EnvStore struct {
	// KeyPath defaults to EnvKeyPath; tests point it at a sandbox key.
	KeyPath string
}

// NewUserEnvStore targets HKCU\Environment.
func NewUserEnvStore() *EnvStore { return &EnvStore{KeyPath: EnvKeyPath} }

// MachinePath reads only the machine component needed to rebuild login PATH.
func MachinePath() (*EnvEntry, error) {
	key, err := openKey(syscall.HKEY_LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`, KeyQueryValue)
	if errors.Is(err, ErrorFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()
	typ, value, err := key.QueryString("Path")
	if errors.Is(err, ErrorFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if typ != RegSZ && typ != RegExpandSZ {
		return nil, nil
	}
	return &EnvEntry{Name: "PATH", Type: typ, Value: value}, nil
}

// List returns every value of the key, sorted by name.
func (s *EnvStore) List() ([]EnvEntry, error) {
	return s.list(true)
}

// ListRaw returns the literal strings: login exec must expand against the clean
// child environment, never against stale values in the EnvBox process.
func (s *EnvStore) ListRaw() ([]EnvEntry, error) { return s.list(false) }

func (s *EnvStore) list(expand bool) ([]EnvEntry, error) {
	key, err := openKey(syscall.HKEY_CURRENT_USER, s.path(), KeyQueryValue)
	if errors.Is(err, ErrorFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()

	values, err := key.Values()
	if err != nil {
		return nil, err
	}
	entries := make([]EnvEntry, 0, len(values))
	for _, v := range values {
		entry := EnvEntry{Name: v.Name, Type: v.Type}
		switch v.Type {
		case RegSZ, RegExpandSZ:
			entry.Value = decodeUTF16(v.Data)
			if expand && v.Type == RegExpandSZ {
				entry.Expanded = ExpandEnvironment(entry.Value)
			} else {
				entry.Expanded = entry.Value
			}
		default:
			// REG_DWORD / REG_BINARY / REG_MULTI_SZ are not environment variables;
			// keep them listed but empty so we never delete them by accident.
			entry.Expanded = ""
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToUpper(entries[i].Name) < strings.ToUpper(entries[j].Name)
	})
	return entries, nil
}

// Remove deletes the named variables, case-insensitively, and reports which ones existed.
func (s *EnvStore) Remove(names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	key, err := openKey(syscall.HKEY_CURRENT_USER, s.path(), KeyQueryValue|KeySetValue)
	if errors.Is(err, ErrorFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()

	existing, err := s.ListRaw()
	if err != nil {
		return nil, err
	}
	return removeOwned(key, existing, names, nil)
}

type registryWriter interface {
	SetString(name, value string, valueType uint32) error
	DeleteValue(name string) error
}

// Only actual AppliedKeys confer ownership. Do not delete unrelated registry
// entries, even if a profile happens to define a secret with the same name.
func removeOwned(key registryWriter, existing []EnvEntry, previous []string, keep map[string]bool) ([]string, error) {
	spelling := make(map[string]string, len(existing))
	for _, entry := range existing {
		if entry.Type == RegSZ || entry.Type == RegExpandSZ {
			spelling[strings.ToUpper(entry.Name)] = entry.Name
		}
	}
	var removed []string
	for _, name := range previous {
		upper := strings.ToUpper(name)
		actual, ok := spelling[upper]
		if !ok || keep[upper] {
			continue
		}
		if err := key.DeleteValue(actual); err != nil {
			return removed, fmt.Errorf("winsys: 清理残留变量 %s 失败：%w", actual, err)
		}
		removed = append(removed, actual)
		delete(spelling, upper)
	}
	sort.Strings(removed)
	return removed, nil
}

// EnvKeyEnv relocates the environment key for development builds, so E2E runs do
// not touch the real HKCU\Environment. Ignored by production builds.
const EnvKeyEnv = "ENVBOX_ENV_KEY"

// NewConfigurableEnvStore returns the real user environment store, or the path
// from ENVBOX_ENV_KEY in development builds.
func NewConfigurableEnvStore() *EnvStore {
	if override := os.Getenv(EnvKeyEnv); override != "" && buildinfo.Channel != "production" {
		return &EnvStore{KeyPath: override}
	}
	return NewUserEnvStore()
}

// ApplyReport describes what Apply changed.
type ApplyReport struct {
	Applied   []string
	Stale     []string
	Warnings  []string
	untracked []untrackedWrite // in-memory undo only; never serialize registry values
}

type untrackedWrite struct{ written, prior EnvEntry }

// RollbackUntracked compensates only successful writes that the last durable vault did not own.
// Restore a pre-existing value (including its raw registry type), never delete it by name alone.
func (s *EnvStore) RollbackUntracked(report ApplyReport) error {
	if len(report.untracked) == 0 {
		return nil
	}
	key, err := openKey(syscall.HKEY_CURRENT_USER, s.path(), KeyQueryValue|KeySetValue)
	if errors.Is(err, ErrorFileNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	return rollbackUntracked(key, report.untracked)
}

func rollbackUntracked(key interface {
	registryWriter
	QueryString(string) (uint32, string, error)
}, writes []untrackedWrite) error {
	var failures []error
	for _, write := range writes {
		name := write.written.Name
		typ, value, err := key.QueryString(name)
		switch {
		case errors.Is(err, ErrorFileNotFound):
			continue
		case err != nil: // report the failure below; do not overwrite a value we could not verify
		case typ != write.written.Type || value != write.written.Value:
			continue // another writer owns it now
		case write.prior.Name != "":
			err = key.SetString(name, write.prior.Value, write.prior.Type)
		default:
			err = key.DeleteValue(name)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("恢复 %s 失败：%w", name, err))
		}
	}
	return errors.Join(failures...)
}

// Apply writes the profile's enabled public variables and removes keys that the
// previously applied profile owned but this one no longer defines.
//
// Windows semantics handled here:
//   - names are case-insensitive, so the existing spelling is reused;
//   - an empty string is a defined-but-empty variable, distinct from missing;
//   - REG_EXPAND_SZ is preserved instead of being frozen into REG_SZ.
func (s *EnvStore) Apply(profile model.EnvProfile, previouslyApplied []string) (ApplyReport, error) {
	if err := model.ValidateProfile(profile); err != nil {
		return ApplyReport{}, err
	}
	if len(profile.PublicVariables()) == 0 {
		removed, err := s.Remove(previouslyApplied)
		return ApplyReport{Stale: removed}, err
	}
	key, err := CreateUserKey(s.path())
	if err != nil {
		return ApplyReport{}, err
	}
	defer key.Close()
	existing, err := s.ListRaw()
	if err != nil {
		return ApplyReport{}, err
	}
	return applyVariables(key, existing, profile, previouslyApplied)
}

func applyVariables(key registryWriter, existing []EnvEntry, profile model.EnvProfile, previous []string) (ApplyReport, error) {
	var report ApplyReport
	owned := make(map[string]bool, len(previous))
	for _, name := range previous {
		owned[strings.ToUpper(name)] = true
	}
	public := profile.PublicVariables()
	sort.Slice(public, func(i, j int) bool {
		return strings.ToUpper(public[i].TrimmedKey()) < strings.ToUpper(public[j].TrimmedKey())
	})
	desired := make(map[string]bool, len(public))
	for _, v := range public {
		desired[strings.ToUpper(v.TrimmedKey())] = true
	}
	entries := make(map[string]EnvEntry, len(existing))
	for _, entry := range existing {
		upper := strings.ToUpper(entry.Name)
		if desired[upper] && entry.Type != RegSZ && entry.Type != RegExpandSZ {
			return report, fmt.Errorf("winsys: %s 不是字符串类型，未覆盖", entry.Name)
		}
		entries[upper] = entry
	}
	var err error
	report.Stale, err = removeOwned(key, existing, previous, desired)
	if err != nil {
		return report, err
	}
	for _, v := range public {
		name := v.TrimmedKey()
		entry := entries[strings.ToUpper(name)]
		if entry.Name != "" && entry.Name != name {
			report.Warnings = append(report.Warnings, fmt.Sprintf("%s 已按注册表里的拼写 %s 写入", name, entry.Name))
			name = entry.Name
		}
		typ := uint32(RegSZ)
		if entry.Type == RegExpandSZ && strings.ContainsRune(v.Value, '%') {
			typ = RegExpandSZ
		}
		if err := key.SetString(name, v.Value, typ); err != nil {
			return report, err
		}
		report.Applied = append(report.Applied, name)
		if !owned[strings.ToUpper(name)] {
			report.untracked = append(report.untracked, untrackedWrite{written: EnvEntry{Name: name, Value: v.Value, Type: typ}, prior: entry})
		}
	}
	sort.Strings(report.Applied)
	return report, nil
}

func (s *EnvStore) path() string {
	if s.KeyPath == "" {
		return EnvKeyPath
	}
	return s.KeyPath
}

func decodeUTF16(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	chars := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		unit := uint16(data[i]) | uint16(data[i+1])<<8
		if unit == 0 {
			break
		}
		chars = append(chars, unit)
	}
	return syscall.UTF16ToString(chars)
}
