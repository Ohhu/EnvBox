//go:build windows

package shell

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ohhu/EnvBox/internal/core/model"
)

func newTestIntegration(t *testing.T) *Integration {
	t.Helper()
	dir := t.TempDir()
	return &Integration{Dir: dir, ProfilePath: filepath.Join(dir, "profile.ps1")}
}

const fixtureValue = "  演示 O’Brien ‘left’ \"quotes\" “标题” $amount\r\nsecond line\nend\t "

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestWriteActivationEncodesValues(t *testing.T) {
	i := newTestIntegration(t)
	profile := model.EnvProfile{ID: "p1", Name: "fixture", Variables: []model.EnvVariable{
		{Key: "PLAIN", Value: "hello world", IsEnabled: true}, {Key: "UNICODE", Value: fixtureValue, IsEnabled: true}, {Key: "EMPTY", IsEnabled: true},
		{Key: "OFF", Value: "ignored"}, {Key: "SENSITIVE", Value: "fictional-private-value", IsEnabled: true, IsSecret: true},
	}}
	if err := i.WriteActivation(profile); err != nil {
		t.Fatal(err)
	}
	content := readTestFile(t, i.activationPath())
	if !strings.HasPrefix(content, "# EnvBox activation snapshot\r\n") {
		t.Fatal("missing header")
	}
	for _, r := range content {
		if r > 127 {
			t.Fatal("generated script must be ASCII on both hosts")
		}
	}
	var n int
	for _, v := range profile.PublicVariables() {
		expression := base64.StdEncoding.EncodeToString([]byte(v.Value))
		line := "$env:" + v.Key + " = [System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + expression + "'))\r\n"
		if !strings.Contains(content, line) {
			t.Errorf("missing single-line assignment for %s", v.Key)
		}
		n++
	}
	if strings.Count(content, "$env:") != n || strings.Contains(content, "SENSITIVE") || strings.Contains(content, "OFF") {
		t.Fatal("unexpected public assignment")
	}
}

func TestInstallIsIdempotentAndUninstallCleans(t *testing.T) {
	integration := newTestIntegration(t)
	original := "# 我的配置\nSet-Alias ll Get-ChildItem\n"
	if err := os.WriteFile(integration.ProfilePath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := integration.Install(); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := integration.Install(); err != nil {
		t.Fatalf("install twice: %v", err)
	}
	raw, _ := os.ReadFile(integration.ProfilePath)
	if strings.Count(string(raw), MarkerStart) != 1 {
		t.Fatalf("managed block duplicated:\n%s", raw)
	}
	if !strings.Contains(string(raw), "Set-Alias ll Get-ChildItem") {
		t.Fatalf("user content must survive:\n%s", raw)
	}
	if !integration.Status().Installed {
		t.Fatal("status should report installed")
	}

	if err := integration.Uninstall(); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	raw, _ = os.ReadFile(integration.ProfilePath)
	if strings.Contains(string(raw), MarkerStart) || strings.Contains(string(raw), "active.ps1") {
		t.Fatalf("block not removed:\n%s", raw)
	}
	if !strings.Contains(string(raw), "Set-Alias ll Get-ChildItem") {
		t.Fatalf("user content lost:\n%s", raw)
	}
}

func TestRefuseAmbiguousOrUnsupportedProfile(t *testing.T) {
	for name, text := range map[string]string{
		"start only": MarkerStart + "\r\n# untouched\r\n", "end only": MarkerEnd + "\r\n", "reversed": MarkerEnd + "\n# untouched\n" + MarkerStart,
		"nested": strings.Join([]string{MarkerStart, MarkerStart, MarkerEnd, MarkerEnd}, "\r\n"), "duplicate": strings.Join([]string{MarkerStart, MarkerEnd, MarkerStart, MarkerEnd}, "\n"),
		"trailing end": strings.Join([]string{MarkerStart, MarkerEnd, MarkerEnd}, "\n"), "UTF-16LE": "\xff\xfe#\x00", "UTF-16BE": "\xfe\xff\x00#", "UTF-7": "+/v8-# fixture", "NUL": "#\x00", "invalid UTF-8": "# \x81\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			i := newTestIntegration(t)
			if err := os.WriteFile(i.ProfilePath, []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
			for _, action := range []func() error{i.Install, i.Uninstall} {
				if err := action(); err == nil {
					t.Fatal("expected refusal")
				}
				if readTestFile(t, i.ProfilePath) != text {
					t.Fatal("refusal changed original bytes")
				}
			}
			if i.Status().Installed {
				t.Fatal("damaged or unsupported profile reported installed")
			}
		})
	}
}

func TestProfileBytesRoundTrip(t *testing.T) {
	for name, original := range map[string]string{
		"empty": "", "only BOM": utf8BOM, "CRLF": utf8BOM + "# 前后空格  \r\n\r\n\t \r\n", "no final EOL": utf8BOM + "# example\r\n# last  ", "single unterminated": "# last",
		"mixed": "# first\r\n# next\n# last\r", "substring": "# example: " + MarkerStart + "\n# marker " + MarkerEnd + " in text\n",
	} {
		t.Run(name, func(t *testing.T) {
			i := newTestIntegration(t)
			if err := os.WriteFile(i.ProfilePath, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			if i.Status().Installed {
				t.Fatal("substring reported as installed")
			}
			if err := i.Install(); err != nil {
				t.Fatal(err)
			}
			installed := readTestFile(t, i.ProfilePath)
			if !strings.HasPrefix(installed, original) {
				t.Fatal("install changed unmanaged bytes")
			}
			if strings.Contains(original, "\r\n") && !strings.Contains(installed, MarkerStart+"\r\n") {
				t.Fatal("managed lines lost CRLF")
			}
			if err := i.Install(); err != nil || readTestFile(t, i.ProfilePath) != installed {
				t.Fatal("second install changed bytes")
			}
			if err := i.Uninstall(); err != nil || readTestFile(t, i.ProfilePath) != original {
				t.Fatal("uninstall did not restore original bytes")
			}
		})
	}
}

func TestReplaceBlockInPlace(t *testing.T) {
	i := newTestIntegration(t)
	prefix := utf8BOM + "# before  \r\n\r\n"
	suffix := "# after \t\n# final"
	old := prefix + "  " + MarkerStart + " \r\n# Old generated line\r\n" + MarkerEnd + "\r\n" + suffix
	if err := os.WriteFile(i.ProfilePath, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if err := i.Install(); err != nil {
		t.Fatal(err)
	}
	got := readTestFile(t, i.ProfilePath)
	if !strings.HasPrefix(got, prefix+MarkerStart+"\r\n") || !strings.HasSuffix(got, MarkerEnd+"\r\n"+suffix) || strings.Contains(got, "Old generated line") {
		t.Fatal("replacement modified bytes outside markers or moved the hook")
	}
	if err := i.Uninstall(); err != nil || readTestFile(t, i.ProfilePath) != prefix+suffix {
		t.Fatal("surrounding bytes not preserved")
	}
}

func TestBothPowerShellParsers(t *testing.T) {
	i := newTestIntegration(t)
	i.Dir = filepath.Join(i.Dir, "路径 [演示] O’Brien 'sample' “title”")
	if err := os.Mkdir(i.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := i.WriteActivation(model.EnvProfile{ID: "p", Name: "fixture", Variables: []model.EnvVariable{{Key: "SAMPLE", Value: fixtureValue, IsEnabled: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := i.Install(); err != nil {
		t.Fatal(err)
	}
	hook := readTestFile(t, i.ProfilePath)
	// The only executable strings below are fixed expressions containing Base64 fixture data.
	// Parse the two files on the actual hosts; never execute a profile or snapshot here.
	literal := func(value string) string {
		return "[System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(value)) + "'))"
	}
	pathExpr, valueExpr := literal(i.activationPath()), literal(fixtureValue)
	if strings.Count(hook, pathExpr) != 2 || strings.Contains(hook, i.activationPath()) {
		t.Fatal("hook did not encode the literal path")
	}
	if !strings.Contains(readTestFile(t, i.activationPath()), "$env:SAMPLE = "+valueExpr+"\r\n") {
		t.Fatal("snapshot expression mismatch")
	}
	check := "$ErrorActionPreference='Stop'; foreach ($p in @($env:ENVBOX_TEST_HOOK,$env:ENVBOX_TEST_SNAPSHOT)) { $errors=$null; $tokens=$null; $null=[System.Management.Automation.Language.Parser]::ParseFile($p,[ref]$tokens,[ref]$errors); if ($errors.Count) { exit 2 } }; if (-not [System.IO.File]::Exists((" + pathExpr + "))) { exit 3 }; if ([System.Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes((" + valueExpr + "))) -cne $env:ENVBOX_TEST_VALUE) { exit 4 }"
	t.Setenv("ENVBOX_TEST_HOOK", i.ProfilePath)
	t.Setenv("ENVBOX_TEST_SNAPSHOT", i.activationPath())
	t.Setenv("ENVBOX_TEST_VALUE", base64.StdEncoding.EncodeToString([]byte(fixtureValue)))
	for _, exe := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(exe, func(t *testing.T) {
			bin, err := exec.LookPath(exe)
			if err != nil {
				t.Skip("PowerShell host not installed")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", check)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("host failed to parse or decode fixture: %v", err)
			}
		})
	}
}

func TestStatusJSONFieldNames(t *testing.T) {
	encoded, err := json.Marshal(Status{Installed: true, ProfilePath: "p", ActivationPath: "a", HasActiveSnapshot: true, ShellName: "powershell"})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"installed", "profilePath", "activationPath", "hasActiveSnapshot", "shellName"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("缺少字段 %q", key)
		}
	}
	if _, ok := decoded["Installed"]; ok {
		t.Error("字段名泄漏成了 Go 导出名")
	}
}
