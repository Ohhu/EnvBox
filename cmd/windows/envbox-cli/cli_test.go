//go:build windows

package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestHelpNeverDispatches(t *testing.T) {
	check := func(args []string, want string) {
		t.Helper()
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(command) (int, error) { t.Fatal("help reached a service"); return 1, nil })
		if code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("args=%q code=%d stdout=%q stderr=%q", args, code, out.String(), errOut.String())
		}
	}
	for _, arg := range []string{"help", "--help", "-h"} {
		check([]string{arg}, "envbox COMMAND")
	}
	for _, topic := range topics {
		tokens := strings.Fields(topic.name)
		check(append([]string{"help"}, tokens...), "envbox "+topic.name)
		for _, flag := range []string{"--help", "-h"} {
			check(append(slices.Clone(tokens), flag), "envbox "+topic.name)
		}
	}
	check([]string{"import", "a.envbox", "--password-stdin", "--help"}, "--password-stdin")
	check([]string{"update", "settings", "--skip-version", "--help"}, "--clear-skip")
	check([]string{"exec", "--secret-stdin", "TOKEN", "--help"}, "--secret-stdin")
}

func TestInvalidArgumentsNeverDispatch(t *testing.T) {
	const secret = "UNEXPECTED-TEST-PASSWORD"
	for _, args := range [][]string{
		{}, {"bogus"}, {"help", "typo"}, {"help", "update", "typo"}, {"help", "update", "install", "x"}, {"update install"}, {"version", "x"}, {"--version", "x"}, {"profiles", "x"},
		{"describe", "OK", "1BAD"}, {"describe", "bad-key"}, {"describe", ""}, {"describe", "--value"}, {"describe", strings.Repeat("A", 129)},
		{"apply", "one", "two"}, {"apply", "--force"}, {"apply", "  "}, {"deactivate", "--force"}, {"uninstall-cleanup", "x"},
		{"shell", "typo"}, {"shell", "status", "x"}, {"shell", "install", "x"}, {"shell", "uninstall", "x"},
		{"update", "typo"}, {"update", "check", "x"}, {"update", "check", "--json", "--json"}, {"update", "download", "--json"}, {"update", "install", "x"}, {"update", "pending", "x"},
		{"update", "settings", "--check"}, {"update", "settings", "--check", "--clear-skip"}, {"update", "settings", "--check", "never"}, {"update", "settings", "--check", "off", "--check", "weekly"},
		{"update", "settings", "--skip-version"}, {"update", "settings", "--skip-version", " "}, {"update", "settings", "--skip-version", "--clear-skip"}, {"update", "settings", "--skip-version", "v1.x"},
		{"update", "settings", "--skip-version", "1.2.3", "--skip-version", "1.2.4"}, {"update", "settings", "--skip-version", "1.2.3", "--clear-skip"}, {"update", "settings", "--clear-skip", "--skip-version", "1.2.3"}, {"update", "settings", "--clear-skip", "--clear-skip"}, {"update", "settings", "--typo"},
		{"import"}, {"import", "a"}, {"import", "--password-stdin"}, {"import", "a", "--password"}, {"import", "a", "--password", ""}, {"import", "a", "--password", "--password-stdin"}, {"import", "a", "--password", "--typo"},
		{"import", "a", "--password", secret, "extra"}, {"import", "a", "--password", secret, "--password", secret}, {"import", "a", "--password", secret, "--password-stdin"}, {"import", "a", "--password-stdin", "--password", secret},
		{"import", "a", "--password-stdin", "--password-stdin"}, {"import", "a", "--password-stdin", secret}, {"import", "a", "--typo=" + secret}, {"import", "a", "--password", secret, "--typo=" + secret},
		{"exec", "--login", "-l", "--", "program"}, {"exec", "--unknown", "--", "target"},
	} {
		var out, errOut bytes.Buffer
		called := false
		code := runCLI(args, &out, &errOut, func(command) (int, error) { called = true; return 0, nil })
		if called || code != 2 || out.Len() != 0 || errOut.Len() == 0 || strings.Contains(errOut.String(), secret) {
			t.Errorf("args=%q dispatched=%t code=%d stdout=%q stderr=%q", args, called, code, out.String(), errOut.String())
		}
	}
}

func TestExecHelpBelongsToChild(t *testing.T) {
	for _, args := range [][]string{{"exec", "--", "target", "--help"}, {"exec", "target", "--help"}, {"exec", "--login", "--", "target", "--help"}, {"exec", "--secret-stdin", "KEY", "--", "target", "--help"}} {
		var out, errOut bytes.Buffer
		code := runCLI(args, &out, &errOut, func(c command) (int, error) {
			if c.name != "exec" || !slices.Equal(c.args, []string{"target", "--help"}) {
				t.Fatalf("wrong child invocation: %v", c.args)
			}
			return 37, nil
		})
		if code != 37 || out.Len() != 0 || errOut.Len() != 0 {
			t.Errorf("child status lost: code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
		}
	}
}

func TestDefaultsAliasesAndRuntimeErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		name string
	}{
		{[]string{"shell"}, "shell status"}, {[]string{"update"}, "update check"}, {[]string{"-v"}, "version"}, {[]string{"--version"}, "version"}, {[]string{"apply"}, "apply"}, {[]string{"apply", "My profile"}, "apply"}, {[]string{"describe", "A_1", "_B"}, "describe"},
	} {
		cmd, err := parseCommand(tc.args)
		if err != nil || cmd.name != tc.name || cmd.help {
			t.Errorf("%q: %q %v", tc.args, cmd.name, err)
		}
	}
	var out, errOut bytes.Buffer
	code := runCLI([]string{"deactivate"}, &out, &errOut, func(command) (int, error) { return 0, errors.New("vault: test failure") })
	if code != 1 || out.Len() != 0 || errOut.String() != "test failure\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
}
