package agentskill

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func realTempDir(t *testing.T) string {
	t.Helper()
	// Darwin's system temp path may start with the /var symlink.
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func fixture(t *testing.T) Installer {
	t.Helper()
	bundle := realTempDir(t)
	i := Installer{Home: realTempDir(t), CLI: filepath.Join(bundle, "Env Box.exe"), Skill: filepath.Join(bundle, "SKILL.md")}
	for _, p := range []string{i.CLI, i.Skill} {
		if err := os.WriteFile(p, []byte("local fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return i
}
func TestInstallAndInspect(t *testing.T) {
	i := fixture(t)
	before := i.Inspect()
	if !before.Ready || len(before.Targets) != 3 {
		t.Fatal(before)
	}
	for _, target := range before.Targets {
		if target.Status != "absent" {
			t.Fatal(target)
		}
	}
	contents, _ := os.ReadDir(i.Home)
	if len(contents) != 0 {
		t.Fatal("status created directories")
	}
	for n, target := range before.Targets {
		for range 2 {
			if err := i.Install(target.ID); err != nil {
				t.Fatal(err)
			}
		}
		if got := i.Inspect().Targets[n].Status; got != "installed" {
			t.Fatal(got)
		}
		for name, want := range map[string]string{pathName: i.CLI + "\n", skillName: "local fixture"} {
			got, err := os.ReadFile(filepath.Join(target.Destination, name))
			if err != nil || string(got) != want {
				t.Fatal(name, string(got), err)
			}
		}
	}
}
func TestNeverOverwritesExistingContent(t *testing.T) {
	for _, kind := range []string{"empty", "custom", "extra", "incomplete"} {
		t.Run(kind, func(t *testing.T) {
			i := fixture(t)
			dest := i.Inspect().Targets[0].Destination
			if kind == "extra" {
				if err := i.Install("claude"); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(dest, 0700); err != nil {
				t.Fatal(err)
			}
			file := map[string]string{"custom": skillName, "extra": "notes", "incomplete": pathName}[kind]
			if file != "" {
				if err := os.WriteFile(filepath.Join(dest, file), []byte("mine"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if i.Inspect().Targets[0].Status != "conflict" || i.Install("claude") == nil {
				t.Fatal("accepted existing directory")
			}
			if file != "" {
				got, err := os.ReadFile(filepath.Join(dest, file))
				if err != nil || string(got) != "mine" {
					t.Fatal("modified user data")
				}
			}
		})
	}
}
func TestUnknownIDAndMissingFilesDoNotWrite(t *testing.T) {
	i := fixture(t)
	if i.Install("../custom") == nil {
		t.Fatal("accepted arbitrary target")
	}
	if err := os.Remove(i.Skill); err != nil {
		t.Fatal(err)
	}
	s := i.Inspect()
	if s.Ready || s.Targets[0].Status != "unavailable" || i.Install("claude") == nil {
		t.Fatal(s)
	}
	dirs, _ := os.ReadDir(i.Home)
	if len(dirs) != 0 {
		t.Fatal(dirs)
	}
}
func TestRedirectedDirectoryRejected(t *testing.T) {
	i := fixture(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(i.Home, ".agents")); err != nil {
		t.Skipf("symlink permission: %v", err)
	}
	if i.Inspect().Targets[1].Status != "conflict" || i.Install("codex") == nil {
		t.Fatal("followed a redirected path")
	}
	dirs, _ := os.ReadDir(outside)
	if len(dirs) != 0 {
		t.Fatal(dirs)
	}
}

func TestConcurrentInstall(t *testing.T) {
	i := fixture(t)
	const workers = 16
	start, results := make(chan struct{}), make(chan error, workers)
	for range workers {
		go func() {
			<-start
			results <- i.Install("codex")
		}()
	}
	close(start)
	for range workers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	target := i.Inspect().Targets[1]
	if target.Status != "installed" {
		t.Fatal(target)
	}
	entries, err := os.ReadDir(filepath.Dir(target.Destination))
	if err != nil || len(entries) != 1 || entries[0].Name() != installName {
		t.Fatalf("unexpected siblings: %v, %v", entries, err)
	}
}

// Arrange a competing entry at the last possible boundary. This exercises the
// real kernel primitive, not just the installed-directory fast path.
func TestPublicationBoundary(t *testing.T) {
	for _, winner := range []string{"empty", "nonempty", "file", "failure", "none"} {
		t.Run(winner, func(t *testing.T) {
			i := fixture(t)
			p, err := i.parent(catalog[0], ensureDir)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			dest := i.Inspect().Targets[0].Destination
			skill, cli := []byte("local fixture"), []byte(i.CLI+"\n")
			var original os.FileInfo
			err = stageAndPublish(p, skill, cli, func(parent, stage *os.File) error {
				if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("destination visible before publish: %v", err)
				}
				for name, want := range map[string][]byte{skillName: skill, pathName: cli} {
					got, err := os.ReadFile(filepath.Join(filepath.Dir(dest), stage.Name(), name))
					if err != nil || !bytes.Equal(got, want) {
						t.Fatalf("incomplete stage %s: %q, %v", name, got, err)
					}
				}
				switch winner {
				case "empty", "nonempty":
					if err := os.Mkdir(dest, 0700); err != nil {
						t.Fatal(err)
					}
					if winner == "nonempty" {
						if err := os.WriteFile(filepath.Join(dest, "notes"), []byte("mine"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				case "file":
					if err := os.WriteFile(dest, []byte("mine"), 0600); err != nil {
						t.Fatal(err)
					}
				case "failure":
					return os.ErrPermission
				}
				if winner != "none" {
					var err error
					original, err = os.Lstat(dest)
					if err != nil {
						t.Fatal(err)
					}
				}
				return publishNoReplace(parent, stage)
			})
			entries, listErr := os.ReadDir(filepath.Dir(dest))
			if listErr != nil {
				t.Fatal(listErr)
			}
			if winner == "failure" {
				if !errors.Is(err, os.ErrPermission) || len(entries) != 0 {
					t.Fatalf("failed attempt leaked a stage/destination: %v, %v", entries, err)
				}
				return
			}
			if len(entries) != 1 || entries[0].Name() != installName {
				t.Fatalf("unexpected siblings: %v", entries)
			}
			if winner == "none" {
				if err != nil || i.Inspect().Targets[0].Status != "installed" {
					t.Fatalf("complete installation not published: %v", err)
				}
				return
			}
			after, statErr := os.Lstat(dest)
			if !errors.Is(err, errConflict) || statErr != nil || !os.SameFile(original, after) {
				t.Fatalf("competitor was not preserved: %v, %v", err, statErr)
			}
			if winner == "empty" {
				files, err := os.ReadDir(dest)
				if err != nil || len(files) != 0 {
					t.Fatalf("changed empty directory: %v, %v", files, err)
				}
			} else {
				name := dest
				if winner == "nonempty" {
					name = filepath.Join(dest, "notes")
				}
				if got, err := os.ReadFile(name); err != nil || string(got) != "mine" {
					t.Fatalf("changed competitor: %q, %v", got, err)
				}
			}
		})
	}
}

func TestInvalidSourcesDoNotWrite(t *testing.T) {
	i := fixture(t)
	check := func(i Installer) {
		t.Helper()
		if i.Inspect().Ready || i.Install("claude") == nil {
			t.Fatal("accepted an invalid source")
		}
		if entries, err := os.ReadDir(i.Home); err != nil || len(entries) != 0 {
			t.Fatalf("changed home: %v, %v", entries, err)
		}
	}
	for _, path := range []string{"", "relative", i.CLI + "\xff", i.CLI + "\r", i.CLI + "\n", i.CLI + "\x00", i.CLI + "\u2028"} {
		if f, err := openAbsolute(path, readFile); !errors.Is(err, os.ErrInvalid) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("invalid path %q: %v", path, err)
		}
		bad := i
		bad.CLI = path
		check(bad)
	}
	for _, contents := range [][]byte{nil, {0xff}, {0}, []byte(" \n\t"), bytes.Repeat([]byte("x"), skillLimit+1)} {
		if err := os.WriteFile(i.Skill, contents, 0600); err != nil {
			t.Fatal(err)
		}
		check(i)
	}
	if err := os.WriteFile(i.Skill, []byte("skill"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(i.CLI, 0); err != nil {
		t.Fatal(err)
	}
	check(i)
	i.CLI = filepath.Dir(i.CLI)
	check(i)
}
