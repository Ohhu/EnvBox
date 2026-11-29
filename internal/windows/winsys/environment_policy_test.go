//go:build windows

package winsys

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Ohhu/EnvBox/internal/core/model"
)

// In-memory sink: these tests never open an HKCU key.
type recordingRegistry struct {
	set        []EnvEntry
	deleted    []string
	failDelete string
}

func (r *recordingRegistry) SetString(name, value string, typ uint32) error {
	r.set = append(r.set, EnvEntry{Name: name, Value: value, Type: typ})
	return nil
}
func (r *recordingRegistry) DeleteValue(name string) error {
	if name == r.failDelete {
		return ErrorAccessDenied
	}
	r.deleted = append(r.deleted, name)
	return nil
}

func TestRegistryOwnershipBoundary(t *testing.T) {
	r := &recordingRegistry{}
	profile := model.EnvProfile{Variables: []model.EnvVariable{
		{Key: "PRIVATE", Value: "fictional", IsSecret: true, IsEnabled: true},
		{Key: "FOREIGN", Value: "fictional", IsSecret: true, IsEnabled: true},
		{Key: "VISIBLE", Value: "%HOME%", IsEnabled: true},
		{Key: "OFF", Value: "disabled"},
	}}
	existing := []EnvEntry{{Name: "Private", Type: RegSZ}, {Name: "Foreign", Type: RegSZ}, {Name: "Visible", Type: RegExpandSZ}, {Name: "Old", Type: RegSZ}, {Name: "Binary", Type: 3}}
	report, err := applyVariables(r, existing, profile, []string{"OLD", "private", "PRiVate", "binary", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.set, []EnvEntry{{Name: "Visible", Value: "%HOME%", Type: RegExpandSZ}}) || !reflect.DeepEqual(report.Applied, []string{"Visible"}) {
		t.Fatal("nonpublic value written, or expansion/type lost")
	}
	if !reflect.DeepEqual(r.deleted, []string{"Old", "Private"}) || !reflect.DeepEqual(report.Stale, []string{"Old", "Private"}) {
		t.Fatal("deletion did not honor actual tracked string keys")
	}
}

func TestRegistryCleanupFailsClosed(t *testing.T) {
	r := &recordingRegistry{failDelete: "Old_Secret"}
	profile := model.EnvProfile{Variables: []model.EnvVariable{{Key: "PUBLIC", Value: "ok", IsEnabled: true}}}
	report, err := applyVariables(r, []EnvEntry{{Name: "Old_Secret", Type: RegSZ}}, profile, []string{"OLD_SECRET"})
	if !errors.Is(err, ErrorAccessDenied) || len(report.Applied) != 0 || len(r.set) != 0 {
		t.Fatal("failed stale-secret deletion must not report success or publish new values")
	}
}

type rollbackRegistry struct {
	recordingRegistry
	entries map[string]EnvEntry
}

func (r *rollbackRegistry) QueryString(name string) (uint32, string, error) {
	if e, found := r.entries[name]; found {
		return e.Type, e.Value, nil
	}
	return 0, "", ErrorFileNotFound
}

func TestRollbackOnlyUndoesConfirmedUntrackedWritesThatStillMatch(t *testing.T) {
	profile := model.EnvProfile{Variables: []model.EnvVariable{
		{Key: "OWNED", Value: "new", IsEnabled: true}, {Key: "NEW", Value: "new", IsEnabled: true},
		{Key: "FOREIGN", Value: "new", IsEnabled: true}, {Key: "CHANGED", Value: "new", IsEnabled: true},
		{Key: "PRIVATE", Value: "vault only", IsEnabled: true, IsSecret: true},
	}}
	before := []EnvEntry{{Name: "Foreign", Value: "%USERPROFILE%", Type: RegExpandSZ}}
	writer := &recordingRegistry{}
	report, err := applyVariables(writer, before, profile, []string{"owned"})
	if err != nil {
		t.Fatal(err)
	}
	undo := &rollbackRegistry{entries: make(map[string]EnvEntry)}
	for _, e := range writer.set {
		undo.entries[e.Name] = e
	}
	undo.entries["CHANGED"] = EnvEntry{Name: "CHANGED", Value: "now external", Type: RegSZ}
	if err := rollbackUntracked(undo, report.untracked); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(undo.deleted, []string{"NEW"}) || !reflect.DeepEqual(undo.set, before) {
		t.Fatal("undo must preserve already-owned, private and externally changed entries")
	}
}
