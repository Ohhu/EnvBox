//go:build windows

package appenv

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

func mockSecret() string {
	return strings.Repeat("虚构😀\r\n", 1800) + "literal ' % ! = no newline"
}

func fixturePayload() *model.VaultPayload {
	id := "one"
	legacyFingerprint := "deadbeefcafe0000"
	return &model.VaultPayload{ActiveProfileID: &id, AppliedFingerprint: &legacyFingerprint, AppliedKeys: []string{"OLD_OWNED"}, Profiles: []model.EnvProfile{
		{ID: id, Name: "demo", Variables: []model.EnvVariable{
			{Key: "PIPE_ME", Value: mockSecret(), IsEnabled: true, IsSecret: true},
			{Key: "EMPTY_SECRET", IsEnabled: true, IsSecret: true},
			{Key: "PUBLIC", Value: "ok", IsEnabled: true},
			{Key: "EMPTY_PUBLIC", IsEnabled: true},
			{Key: "OFF", Value: "disabled"}, {Key: "OFF_SECRET", Value: "disabled", IsSecret: true},
		}},
		{ID: "other", Variables: []model.EnvVariable{{Key: "OTHER_SECRET", Value: "elsewhere", IsSecret: true}, {Key: "SYSTEMROOT", IsSecret: true}, {Key: "OTHER_PUBLIC"}}},
	}}
}

func fixtureProvider(t *testing.T, payload *model.VaultPayload) *Provider {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Provider{
		load: func() (*model.VaultPayload, error) { return payload, nil },
		// Explicit fixture environment: never enumerate the test host's environment or registry.
		inherited: func() []string {
			return []string{"PATH=" + filepath.Dir(exe), "ENVBOX_FIXTURE_CHILD=1", "KeEp=from parent", "public=from parent", "pIpE_mE=parent residue", "PIPE_ME=duplicate", "Old_owNed=deleted", "Off=disabled", "Off_sEcreT=secret", "Other_secreT=elsewhere", "other_public=third party", "SystemRoot=fictional residue", `=D:=D:\work`}
		},
		registry: func() ([]winsys.EnvEntry, error) {
			return []winsys.EnvEntry{
				{Name: "pIPE_mE", Value: "reg residue", Type: winsys.RegSZ},
				{Name: "oLD_OwnED", Value: "old", Type: winsys.RegSZ},
				{Name: "OTHER_SECRET", Value: "old", Type: winsys.RegSZ},
				{Name: "Public", Value: "reg public", Type: winsys.RegSZ},
				{Name: "Keep", Value: "from registry", Type: winsys.RegSZ},
				{Name: "EXP", Value: "%PIPE_ME%/%PUBlic%", Expanded: "parent residue/reg public", Type: winsys.RegExpandSZ},
				{Name: "not_string", Type: 3},
			}, nil
		},
	}
}

func TestLoginBuildsPathFromCleanMachineAndFreshUserEntries(t *testing.T) {
	payload := fixturePayload()
	active := payload.ActiveProfile()
	inherited := []string{"PATH=C:/old", "SDK=C:/stale", "PIPE_ME=residue"}
	registry := []winsys.EnvEntry{{Name: "Path", Type: winsys.RegExpandSZ, Value: "%SDK%/bin"}, {Name: "SDK", Type: winsys.RegSZ, Value: "C:/fresh"}, {Name: "Tool", Type: winsys.RegExpandSZ, Value: "%PATH%/%PIPE_ME%"}}
	machine := &winsys.EnvEntry{Name: "PATH", Type: winsys.RegSZ, Value: "C:/system"}
	env := childEnvironment(payload, active, inherited, registry, machine)
	if env["PATH"] != "C:/system;C:/fresh/bin" || env["TOOL"] != "C:/system;C:/fresh/bin/%PIPE_ME%" {
		t.Fatal("unexpected login paths", env["PATH"], env["TOOL"])
	}
	active.Variables = append(active.Variables, model.EnvVariable{Key: "Path", IsSecret: true, IsEnabled: true})
	if _, ok := childEnvironment(payload, active, inherited, registry, machine)["PATH"]; ok {
		t.Fatal("managed PATH must remain absent")
	}
}

func TestDescribeMetadata(t *testing.T) {
	payload := fixturePayload()
	p := fixtureProvider(t, payload)
	d, err := p.Describe([]string{"pipe_ME", "EMPTY_PUBLIC", "unknown", "OFF"})
	if err != nil {
		t.Fatal(err)
	}
	if !d.Available || d.Count != 2 || d.Profile != "demo" || !reflect.DeepEqual(d.Missing, []string{"unknown", "OFF"}) {
		t.Fatal("incorrect filtered description")
	}
	if d.Generation == "deadbeefcafe" {
		t.Fatal("exposed legacy applied fingerprint")
	}
	raw, err := json.Marshal(d.Vars)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows[1], map[string]any{"name": "PIPE_ME", "isSecret": true}) {
		t.Fatal("secret metadata has fields besides name and isSecret")
	}
	if !reflect.DeepEqual(rows[0], map[string]any{"name": "EMPTY_PUBLIC", "isSecret": false, "length": float64(0), "fingerprint": "sha256:e3b0c44298fc1c14"}) {
		t.Fatal("wrong metadata for empty public value")
	}
	// Rotation and length changes must not change either the row or generation.
	payload.Profiles[0].Variables[0].Value = "different mock value"
	after, err := p.Describe([]string{"pipe_ME", "EMPTY_PUBLIC", "unknown", "OFF"})
	if err != nil || !reflect.DeepEqual(d, after) {
		t.Fatal("describe changes when only a secret rotates")
	}
	payload.ActiveProfileID = nil
	d, err = p.Describe([]string{"public"})
	if err != nil || d.Available || d.Generation != "" || len(d.Vars) != 0 || !reflect.DeepEqual(d.Missing, []string{"public"}) {
		t.Fatal("wrong inactive description")
	}
}

func TestFixtureCommand(t *testing.T) {
	if os.Getenv("ENVBOX_FIXTURE_CHILD") != "1" {
		return
	}
	// Examine only this helper's synthetic environment, never the broker/test host.
	for _, s := range append(os.Environ(), os.Args...) {
		if strings.Contains(s, mockSecret()) {
			os.Exit(18)
		}
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 4 {
		os.Exit(10)
	}
	mode, marker := args[1], args[2]
	if marker != "" {
		if err := os.WriteFile(marker, []byte("started"), 0600); err != nil {
			os.Exit(11)
		}
	}
	if !reflect.DeepEqual(args[3:], []string{"--secret-stdin", "literal with spaces", "quote\"x", ""}) {
		os.Exit(12)
	}
	for _, name := range []string{"PIPE_ME", "EMPTY_SECRET", "OFF", "OFF_SECRET", "OTHER_SECRET", "OLD_OWNED", "NOT_STRING"} {
		if _, ok := os.LookupEnv(name); ok {
			os.Exit(13)
		}
	}
	// Windows itself can synthesize a real system root; the broker must never restore the parent value.
	if os.Getenv("SYSTEMROOT") == "fictional residue" || os.Getenv("PUBLIC") != "ok" || os.Getenv("OTHER_PUBLIC") != "third party" {
		os.Exit(14)
	}
	if strings.Contains(mode, "login") {
		if os.Getenv("KEEP") != "from registry" || os.Getenv("EXP") != "%PIPE_ME%/ok" {
			os.Exit(15)
		}
	} else if os.Getenv("KEEP") != "from parent" {
		os.Exit(16)
	}
	want := "ordinary stdin\n"
	switch {
	case strings.HasPrefix(mode, "secret"):
		want = mockSecret()
	case strings.HasPrefix(mode, "empty"):
		want = ""
	case mode == "exit":
		os.Exit(27)
	}
	b, err := io.ReadAll(os.Stdin)
	if err != nil || string(b) != want {
		os.Exit(17)
	}
	os.Exit(0)
}

func fixtureArgv(t *testing.T, mode, marker string) []string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The test executable is only on the synthetic child PATH, not the host PATH.
	return []string{filepath.Base(path), "-test.run=^TestFixtureCommand$", "--", mode, marker, "--secret-stdin", "literal with spaces", "quote\"x", ""}
}

func TestRunChild(t *testing.T) {
	// Guard against os/exec restoring the broker's SYSTEMROOT behind our back.
	t.Setenv("SYSTEMROOT", "fictional residue")
	for _, tc := range []struct {
		mode, key string
		code      int
	}{{"ordinary", "", 0}, {"ordinary-login", "", 0}, {"secret-login", "pIpE_mE", 0}, {"secret", "PIPE_ME", 0}, {"empty", "EMPTY_SECRET", 0}, {"exit", "", 27}} {
		t.Run(tc.mode, func(t *testing.T) {
			p := fixtureProvider(t, fixturePayload())
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			stdin, err := os.Create(filepath.Join(dir, "ordinary.in"))
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			if _, err := stdin.WriteString("ordinary stdin\n"); err != nil {
				t.Fatal(err)
			}
			if _, err := stdin.Seek(0, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			var key *string
			if tc.key != "" {
				key = &tc.key
			}
			code, err := p.Run(fixtureArgv(t, tc.mode, marker), ExecuteOptions{Login: strings.Contains(tc.mode, "login"), SecretStdin: key}, stdin, os.Stdout, os.Stderr)
			if err != nil || code != tc.code {
				t.Fatalf("child status = %d, err = %v", code, err)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("child did not start")
			}
			if key != nil {
				pos, err := stdin.Seek(0, io.SeekCurrent)
				if err != nil || pos != 0 {
					t.Fatal("secret mode consumed the caller's stdin")
				}
			}
		})
	}
}

func TestInvalidSelectionNeverStartsChild(t *testing.T) {
	for _, tc := range []struct {
		key      string
		inactive bool
	}{{"PUBLIC", false}, {"missing", false}, {"OFF_SECRET", false}, {"OTHER_SECRET", false}, {"!", false}, {"", false}, {"PIPE_ME", true}} {
		t.Run(tc.key, func(t *testing.T) {
			payload := fixturePayload()
			if tc.inactive {
				payload.ActiveProfileID = nil
			}
			p := fixtureProvider(t, payload)
			marker := filepath.Join(t.TempDir(), "started")
			key := tc.key
			p.registry = func() ([]winsys.EnvEntry, error) {
				t.Fatal("invalid request reached login environment")
				return nil, nil
			}
			_, err := p.Run(fixtureArgv(t, "secret", marker), ExecuteOptions{Login: true, SecretStdin: &key}, os.Stdin, os.Stdout, os.Stderr)
			if err == nil {
				t.Fatal("invalid request accepted")
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("child was started")
			}
		})
	}
}

func TestUnavailableVaultOrLoginNeverStartsChild(t *testing.T) {
	for _, mode := range []string{"vault", "inactive", "registry"} {
		t.Run(mode, func(t *testing.T) {
			payload := fixturePayload()
			p := fixtureProvider(t, payload)
			switch mode {
			case "inactive":
				payload.ActiveProfileID = nil
			case "vault":
				p.load = func() (*model.VaultPayload, error) { return nil, errors.New("unavailable") }
			case "registry":
				p.registry = func() ([]winsys.EnvEntry, error) { return nil, errors.New("unavailable") }
			}
			marker := filepath.Join(t.TempDir(), "started")
			if _, err := p.Run(fixtureArgv(t, "ordinary", marker), ExecuteOptions{Login: true}, os.Stdin, os.Stdout, os.Stderr); err == nil {
				t.Fatal("invalid request succeeded")
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("target was started")
			}
		})
	}
}
