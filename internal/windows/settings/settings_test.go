//go:build windows

package settings

import (
	"errors"
	"github.com/Ohhu/EnvBox/internal/windows/fsx"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func withConfigDir(t *testing.T) {
	t.Helper()
	t.Setenv("ENVBOX_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
}

func TestLoadReturnsDefaultsWhenMissing(t *testing.T) {
	withConfigDir(t)
	got := Load()
	if got.Update.Check != CheckDaily {
		t.Fatalf("unexpected defaults: %+v", got.Update)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	withConfigDir(t)
	changed := Default()
	changed.Update.SkippedVersion = "1.2.0"
	changed.Update.MarkChecked(time.Date(2026, 11, 2, 4, 0, 0, 0, time.UTC), "no-update")
	if err := changed.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded := Load()
	if loaded.Update.Check != CheckDaily || loaded.Update.SkippedVersion != "1.2.0" {
		t.Fatalf("round trip mismatch: %+v", loaded.Update)
	}
	if loaded.Update.LastResult != "no-update" {
		t.Fatalf("last result lost: %+v", loaded.Update)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("ENVBOX_CONFIG_DIR"), FileName)); err != nil {
		t.Fatalf("settings file missing: %v", err)
	}
}

func TestMutateSerialisesUpdates(t *testing.T) {
	withConfigDir(t)
	if err := Mutate(func(current *Settings) error {
		current.Update.SkippedVersion = "2.0.0"
		return nil
	}); err != nil {
		t.Fatalf("mutate: %v", err)
	}
	if got := Load().Update.SkippedVersion; got != "2.0.0" {
		t.Fatalf("mutate did not persist: %q", got)
	}
}

func TestCompetingSettingsWriter(t *testing.T) {
	if os.Getenv("ENVBOX_TEST_SETTINGS_WRITER") != "1" {
		return
	}
	err := Mutate(func(_ *Settings) error { t.Fatal("entered a locked transaction"); return nil })
	if !errors.Is(err, fsx.ErrBusy) {
		t.Fatalf("expected conflict: %v", err)
	}
}

func TestConcurrentProcessCannotOverwritePreferences(t *testing.T) {
	withConfigDir(t)
	err := Mutate(func(s *Settings) error {
		child := exec.Command(os.Args[0], "-test.run=^TestCompetingSettingsWriter$")
		child.Env = append(os.Environ(), "ENVBOX_TEST_SETTINGS_WRITER=1")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Run(); err != nil {
			return err
		}
		s.Update.Check = CheckOff
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := Load().Update.Check; got != CheckOff {
		t.Fatalf("lost change: %s", got)
	}
}

func TestCorruptSettingsAreNotOverwritten(t *testing.T) {
	withConfigDir(t)
	path, err := Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"broken", "null"} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Mutate(func(_ *Settings) error { t.Fatal("edited corrupt settings"); return nil }); err == nil {
			t.Fatal("expected failure")
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != bad {
			t.Fatal("original contents lost", err)
		}
	}
}

func TestDueForCheck(t *testing.T) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	update := Update{Check: CheckDaily}
	if !update.DueForCheck(now) {
		t.Fatal("never checked should be due")
	}
	update.MarkChecked(now.Add(-time.Hour), "up-to-date")
	if update.DueForCheck(now) {
		t.Fatal("checked an hour ago should not be due")
	}
	update.MarkChecked(now.Add(-25*time.Hour), "up-to-date")
	if !update.DueForCheck(now) {
		t.Fatal("daily check overdue")
	}
	update.Check = CheckOff
	if update.DueForCheck(now.Add(72 * time.Hour)) {
		t.Fatal("off must never be due")
	}
}
