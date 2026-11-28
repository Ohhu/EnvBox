//go:build windows

package fsx

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileLimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(path, []byte("1234"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadFileLimited(path, 4); err != nil || string(data) != "1234" {
		t.Fatalf("exact limit: %v", err)
	}
	if _, err := ReadFileLimited(path, 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over limit: %v", err)
	}
	if _, err := ReadFileLimited(filepath.Dir(path), 10); err == nil {
		t.Fatal("accepted directory")
	}
}
