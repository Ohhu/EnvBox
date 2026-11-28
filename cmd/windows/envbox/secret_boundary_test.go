//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func TestWithdrawLegacySecretWithoutPublishingPendingEdits(t *testing.T) {
	app := newTestApp(t)
	backend := app.env.(*fakeEnv)
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	id := payload.Profiles[0].ID
	payload.ActiveProfileID = &id
	payload.AppliedKeys = []string{"api_TOKEN", "REGION"}
	if err := app.store.Save(payload); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(app.shell.Dir, "active.ps1")
	if err := os.WriteFile(snapshot, []byte("fixture-only"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.cleanLegacyEnvironment(); err != nil {
		t.Fatal(err)
	}
	if err := app.cleanLegacyEnvironment(); err != nil {
		t.Fatal(err)
	}
	if len(backend.removed) != 1 || backend.removed[0] != "api_TOKEN" {
		t.Fatal("removed unowned key or failed to revoke key")
	}
	if _, err := os.Stat(snapshot); !os.IsNotExist(err) {
		t.Fatal("old snapshot not removed")
	}
	clean, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(clean.AppliedKeys) != 1 || clean.AppliedKeys[0] != "REGION" || clean.ActiveProfile() == nil {
		t.Fatal("lost active profile or public ownership")
	}
}

func TestStartupRetiresOldPolicyAndOrphanSnapshot(t *testing.T) {
	app := newTestApp(t) // no active profile
	files := []string{filepath.Join(app.shell.Dir, "mcp.json"), filepath.Join(app.shell.Dir, "active.ps1")}
	for _, f := range files {
		if err := os.WriteFile(f, []byte("legacy synthetic fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.cleanLegacyEnvironment(); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatal("obsolete state retained")
		}
	}
}

func TestSystemValueOnlyReturnedOnExplicitReveal(t *testing.T) {
	app := newTestApp(t)
	app.env.(*fakeEnv).entries = []winsys.EnvEntry{{Name: "API_TOKEN", Value: "synthetic-only", Expanded: "synthetic-only", Type: winsys.RegSZ}}
	state, err := app.State()
	if err != nil {
		t.Fatal(err)
	}
	if state.System[0].Value != maskedValue {
		t.Fatal("state contained secret")
	}
	result, err := app.Dispatch("reveal", `{"systemKey":"API_TOKEN"}`)
	if err != nil || !result.OK || result.Value != "synthetic-only" || result.State != nil {
		t.Fatal("explicit reveal should return only the selected item")
	}
}
