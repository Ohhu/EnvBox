//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ohhu/EnvBox/internal/windows/settings"
	"github.com/Ohhu/EnvBox/internal/windows/update"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func TestSettingsReadOnlyAndSelectiveChanges(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "EnvBox")
	t.Setenv(winsys.ConfigDirEnv, dir)
	t.Setenv("LOCALAPPDATA", root)
	path, err := settings.Path()
	if err != nil || path != filepath.Join(dir, settings.FileName) {
		t.Fatal("settings path was not isolated")
	}
	run := func(args ...string) settings.Settings {
		t.Helper()
		cmd, err := parseCommand(append([]string{"update", "settings"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err = cmdUpdate(&out, cmd); err != nil {
			t.Fatal(err)
		}
		var got settings.Settings
		if err = json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if run().Update.Check != settings.CheckDaily {
		t.Fatal("default settings missing")
	}
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("read-only settings created its directory: %v", err)
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Reading must not even reformat an existing file or remove unknown fields.
	seed := "{\n \"update\":{\"check\":\"daily\",\"etag\":\"fixture\"},\"future\":true\n}\n"
	if err = os.WriteFile(path, []byte(seed), 0600); err != nil {
		t.Fatal(err)
	}
	if run().Update.ETag != "fixture" {
		t.Fatal("did not read existing settings")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != seed {
		t.Fatal("read-only settings rewrote the file")
	}
	changed := run("--check", "weekly", "--skip-version", "v2.0.1").Update
	if changed.Check != settings.CheckWeekly || changed.SkippedVersion != "2.0.1" || changed.ETag != "fixture" {
		t.Errorf("unexpected changes: %+v", changed)
	}
	cleared := run("--clear-skip").Update
	if cleared.Check != settings.CheckWeekly || cleared.SkippedVersion != "" || cleared.ETag != "fixture" {
		t.Error("clear-skip changed unrelated settings")
	}
	if run().Update != cleared {
		t.Error("selective changes were not persisted")
	}
}

func TestUpdateCheckOutputs(t *testing.T) {
	info := &update.Available{Version: "2.0.0", Current: "1.0.0"}
	for _, jsonMode := range []bool{false, true} {
		var out bytes.Buffer
		if err := writeUpdateCheck(&out, jsonMode, info, nil); err != nil || !strings.Contains(out.String(), "2.0.0") || jsonMode && !json.Valid(out.Bytes()) {
			t.Fatal("available version not reported")
		}
		out.Reset()
		if err := writeUpdateCheck(&out, jsonMode, nil, update.ErrNoUpdate); err != nil || out.Len() == 0 || jsonMode && !json.Valid(out.Bytes()) {
			t.Fatal("no update should be a successful result")
		}
		out.Reset()
		if err := writeUpdateCheck(&out, jsonMode, nil, errors.New("network unavailable")); err == nil || out.Len() != 0 {
			t.Fatal("hard failure written to stdout or treated as success")
		}
	}
}
