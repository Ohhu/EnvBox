package agentskill

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWindowsJunctionRejected(t *testing.T) {
	for _, rel := range []string{".agents", filepath.Join(".agents", "skills"), filepath.Join(".agents", "skills", installName), "bundle"} {
		t.Run(rel, func(t *testing.T) {
			i := fixture(t)
			outside := realTempDir(t)
			// Use fixed relative cmd arguments, including the target. A junction on
			// NTFS needs no symbolic-link privilege or Developer Mode.
			i.Home = filepath.Join(outside, "home")
			link := filepath.Join(i.Home, rel)
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(outside, "target")
			if err := os.Mkdir(target, 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", filepath.Join("home", rel), "target")
			cmd.Dir = outside
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("mklink /J: %v: %s", err, output)
			}
			st, err := os.Lstat(link)
			if err != nil {
				t.Fatal(err)
			}
			attrs, ok := st.Sys().(*syscall.Win32FileAttributeData)
			if !ok || attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 || !redirected(st) {
				t.Fatalf("junction not identified: Sys()=%T, mode=%v", st.Sys(), st.Mode())
			}
			// A real, resolvable junction, not a broken link that would fail anyway.
			through, err := os.Stat(link)
			actual, statErr := os.Stat(target)
			if err != nil || statErr != nil || !os.SameFile(through, actual) {
				t.Fatalf("wrong junction target: %v, %v", err, statErr)
			}
			if rel == "bundle" {
				if err := os.WriteFile(filepath.Join(target, skillName), []byte("valid source"), 0600); err != nil {
					t.Fatal(err)
				}
				i.Skill = filepath.Join(link, skillName)
				if i.Inspect().Ready || i.Install("codex") == nil {
					t.Fatal("accepted redirected source directory")
				}
				return
			}
			if i.Inspect().Targets[1].Status != "conflict" || i.Install("codex") == nil {
				t.Fatal("accepted redirected target directory")
			}
			if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
				t.Fatalf("changed junction target: %v, %v", entries, err)
			}
		})
	}
}
