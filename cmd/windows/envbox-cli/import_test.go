//go:build windows

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Ohhu/EnvBox/internal/core/cryptox"
	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/core/portable"
)

func TestImportPasswordFraming(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"abcdefgh", "abcdefgh"}, {"abcdefgh\n", "abcdefgh"}, {"abcdefgh\r\n", "abcdefgh"}, {" abc\tdef \r\n", " abc\tdef "},
		{"abcdefgh\r", "abcdefgh\r"}, {"abc\ndef\n\n", "abc\ndef\n"}, {"abc\r\ndef\r\n\r\n", "abc\r\ndef\r\n"}, {"        \r\n", "        "},
		{strings.Repeat("🍎", 1024) + "\r\n", strings.Repeat("🍎", 1024)},
	} {
		got, err := readImportPassword(strings.NewReader(tc.input))
		if err != nil || got != tc.want {
			t.Errorf("framing changed password (%d bytes): %v", len(tc.input), err)
		}
	}
	for _, s := range []string{"", "\n", "\r\n", "\xff", strings.Repeat("p", 4097) + "\r\n"} {
		if _, err := readImportPassword(strings.NewReader(s)); err == nil {
			t.Errorf("accepted invalid password stream (%d bytes)", len(s))
		}
	}
	const marker = "PRIVATE-INPUT-MARKER"
	if _, err := readImportPassword(iotest.ErrReader(errors.New(marker))); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("stdin diagnostic disclosed data or read succeeded")
	}
	r := strings.NewReader(strings.Repeat("p", 10_000))
	if _, err := readImportPassword(r); err == nil || r.Len() != 10_000-(4096+3) {
		t.Fatalf("unbounded stdin read: remaining=%d", r.Len())
	}
}

func TestImportArchiveWithoutUserStore(t *testing.T) {
	const password = "  phrase-密码\t "
	profiles := []model.EnvProfile{{ID: "sample", Name: "fixture", CreatedAt: model.Now(), UpdatedAt: model.Now()}}
	data, err := portable.Export(profiles, password, cryptox.MinIterations, model.Now())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "import fixture.envbox")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args  []string
		stdin io.Reader
	}{
		{[]string{"--password-stdin", file}, strings.NewReader(password + "\r\n")},
		{[]string{file, "--password", password}, iotest.ErrReader(errors.New("must not read stdin"))},
	} {
		o, err := parseImport(tc.args)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		merged := 0
		err = cmdImport(o, tc.stdin, &out, func(items []model.EnvProfile) error {
			merged++
			if len(items) != 1 || items[0].ID != "sample" {
				t.Fatal("unexpected archive")
			}
			return nil
		})
		if err != nil || merged != 1 || !strings.Contains(out.String(), "已导入 1 个配置") || strings.Contains(out.String(), password) {
			t.Fatalf("import result: merged=%d err=%v", merged, err)
		}
	}
	var out bytes.Buffer
	mustNotMerge := func([]model.EnvProfile) error { t.Fatal("invalid file or password reached merge"); return nil }
	for _, tc := range []struct {
		o   importOptions
		raw string
	}{
		{importOptions{path: file, stdin: true}, "not-the-password"}, {importOptions{path: filepath.Join(t.TempDir(), password), password: password}, ""},
	} {
		err = cmdImport(tc.o, strings.NewReader(tc.raw), &out, mustNotMerge)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), password) || tc.raw != "" && strings.Contains(err.Error(), tc.raw) {
			t.Fatal("unsafe failure message or unexpected stdout")
		}
	}
	err = cmdImport(importOptions{path: file, password: password}, nil, &out, func([]model.EnvProfile) error { return errors.New("conflicting profile: " + password) })
	if err == nil || strings.Contains(err.Error(), password) || out.Len() != 0 {
		t.Fatal("merge error leaked password or reported success")
	}
}

func TestImportConflictGuidance(t *testing.T) {
	existing := []model.EnvProfile{{ID: "LOCAL-ID", Name: "Work"}}
	for _, tc := range []struct{ id, name, want string }{
		{"LOCAL-ID", "Work", "新建"}, {"local-id", "Other", "新建"}, {"new-id", " work ", "配置名"}, {"different", "Test", ""},
	} {
		err := checkImportConflicts(existing, []model.EnvProfile{{ID: tc.id, Name: tc.name}})
		if tc.want == "" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("wrong advice for id=%q name=%q: %v", tc.id, tc.name, err)
		}
		if tc.want == "新建" && !strings.Contains(err.Error(), "改名不会改变 ID") {
			t.Error("renaming alone cannot resolve an ID conflict")
		}
	}
}
