//go:build windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func TestShellCommandsRespectVaultWriter(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "EnvBox")
	home := filepath.Join(root, "home")
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv(winsys.ConfigDirEnv, dir)
	store, err := vault.NewStore()
	if err != nil || filepath.Dir(store.Path) != dir {
		t.Fatal("vault path was not isolated")
	}
	integration := shell.Integration{Dir: dir, ProfilePath: filepath.Join(home, "Documents", "WindowsPowerShell", "profile.ps1")}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	current := integration.Status()
	if err = os.WriteFile(current.ActivationPath, []byte("snapshot fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = integration.Install(); err != nil {
		t.Fatal(err)
	}
	// Invalid bytes prove a contending install does not load the vault before it has the lock.
	if err = os.WriteFile(store.Path, []byte("not a vault"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(integration.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	err = store.WithWriteLock(func(*vault.Store) error {
		for _, action := range []string{"shell install", "shell uninstall"} {
			var out bytes.Buffer
			if got := cmdShell(&out, action); !errors.Is(got, vault.ErrBusy) || out.Len() != 0 {
				t.Fatalf("%s while busy: %v", action, got)
			}
		}
		var out bytes.Buffer
		if err := cmdShell(&out, "shell status"); err != nil || out.Len() == 0 {
			t.Fatal("read-only shell status should not require writer lock")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(current.ActivationPath); err != nil || string(raw) != "snapshot fixture" {
		t.Fatal("contending command changed snapshot")
	}
	if raw, err := os.ReadFile(integration.ProfilePath); err != nil || !bytes.Equal(raw, saved) {
		t.Fatal("contending command changed shell profile")
	}
	// Uninstall must not need to decrypt a damaged vault, but still holds its writer lock.
	var out bytes.Buffer
	if err := cmdShell(&out, "shell uninstall"); err != nil {
		t.Fatal(err)
	}
	if status := integration.Status(); status.Installed || status.HasActiveSnapshot {
		t.Fatal("uninstall left the integration in place")
	}
}
