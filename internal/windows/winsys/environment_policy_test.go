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
