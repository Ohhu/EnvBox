//go:build windows

package main

import (
	"reflect"
	"testing"
)

func TestParseExec(t *testing.T) {
	for _, tc := range []struct {
		args, want []string
		login      bool
		key        string
	}{
		{[]string{"program", "--", "arg"}, []string{"program", "--", "arg"}, false, ""},
		{[]string{"--login", "--", "program", "--secret-stdin", "CHILD_FLAG"}, []string{"program", "--secret-stdin", "CHILD_FLAG"}, true, ""},
		{[]string{"--secret-stdin", "KEY", "--login", "--", "program", "", "a b"}, []string{"program", "", "a b"}, true, "KEY"},
	} {
		o, argv, err := parseExec(tc.args)
		if err != nil || o.Login != tc.login || !reflect.DeepEqual(argv, tc.want) {
			t.Fatalf("unexpected parse: %v %v", argv, err)
		}
		if tc.key == "" {
			if o.SecretStdin != nil {
				t.Fatal("unexpected secret selection")
			}
		} else if o.SecretStdin == nil || *o.SecretStdin != tc.key {
			t.Fatal("wrong secret selection")
		}
	}
}

func TestParseExecRejectsInvalidRequest(t *testing.T) {
	for _, args := range [][]string{
		nil, {"--"}, {"--", ""}, {"--login"}, {"--unknown", "--", "target"}, {"--secret-stdin"}, {"--secret-stdin", ""}, {"--secret-stdin", "--", "target"}, {"--secret-stdin", "NOT-VALID", "--", "target"}, {"--secret-stdin", "ONE", "target"}, {"--secret-stdin", "ONE", "extra", "--", "target"}, {"--secret-stdin", "ONE", "--secret-stdin", "ONE", "--", "target"}, {"--secret-stdin", "ONE", "--secret-stdin", "TWO", "--", "target"}, {"--secret-stdin", "ONE", "--"}, {"--secret-stdin", "ONE", "--", ""},
	} {
		if _, _, err := parseExec(args); err == nil {
			t.Errorf("accepted invalid request %q", args)
		}
	}
}
