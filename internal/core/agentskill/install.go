// Package agentskill installs the bundled, local Agent Skill without touching a vault or shell.
package agentskill

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Target struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Destination string `json:"destination"`
	Status      string `json:"status"`
}

type Setup struct {
	Ready   bool     `json:"ready"`
	Targets []Target `json:"targets"`
}

type Installer struct{ Home, CLI, Skill string }
type agent struct{ id, label, dir string }

var catalog = [...]agent{{"claude", "Claude Code", ".claude"}, {"codex", "Codex", ".agents"}, {"cursor", "Cursor", ".cursor"}}

const skillName = "SKILL.md"
const pathName = "CLI_PATH.txt"
const installName = "envbox"
const skillLimit = 128 << 10

// All child operations use a single component relative to an open directory.
type openMode int

const (
	readDir openMode = iota
	ensureDir
	newDir
	readFile
	newFile
)

var errConflict = errors.New("目标已存在或被重定向，未覆盖任何文件。请先检查目标目录")

// Start at the volume root so a redirected ancestor of the bundle or home is
// not silently followed. Do not clean away components of a path we will publish.
func openAbsolute(path string, mode openMode) (*os.File, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || filepath.Clean(path) != filepath.FromSlash(path) ||
		strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
		return nil, os.ErrInvalid
	}
	vol := filepath.VolumeName(path)
	// Accept filesystem paths, not Win32 device namespaces.
	if v := filepath.ToSlash(vol); strings.HasPrefix(v, "//?/") || strings.HasPrefix(v, "//./") || strings.HasPrefix(v, "/??/") {
		return nil, os.ErrInvalid
	}
	dir, err := openVolume(vol + string(filepath.Separator))
	if err != nil {
		return nil, err
	}
	rest := strings.TrimPrefix(filepath.ToSlash(path[len(vol):]), "/")
	if rest == "" && mode != readDir {
		dir.Close()
		return nil, os.ErrInvalid
	}
	for rest != "" {
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		if !filepath.IsLocal(name) || name == "." {
			dir.Close()
			return nil, os.ErrInvalid
		}
		kind := readDir
		if rest == "" {
			kind = mode
		}
		next, err := openAt(dir, name, kind)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func regular(f *os.File) (os.FileInfo, error) {
	st, err := f.Stat()
	if err == nil && (!st.Mode().IsRegular() || redirected(st) || st.Size() <= 0) {
		err = errConflict
	}
	return st, err
}

func (i Installer) source() ([]byte, error) {
	cli, err := openAbsolute(i.CLI, readFile)
	if err == nil {
		_, err = regular(cli)
		cli.Close()
	}
	if err != nil {
		return nil, errors.New("配套的 CLI 或其路径无效，请使用完整的 EnvBox 安装包")
	}
	f, err := openAbsolute(i.Skill, readFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := regular(f); err != nil || st.Size() > skillLimit {
		return nil, errors.New("内置 Skill 文件无效")
	}
	b, err := io.ReadAll(io.LimitReader(f, skillLimit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > skillLimit || len(bytes.TrimSpace(b)) == 0 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, errors.New("内置 Skill 文件无效")
	}
	return b, nil
}

func (i Installer) parent(a agent, mode openMode) (*os.File, error) {
	// Home is the caller's single-user profile, not a volume or shared scratch
	// root. Keep fixed parents: another installer can already hold them open.
	if filepath.Dir(i.Home) == i.Home {
		return nil, os.ErrInvalid
	}
	root, err := openAbsolute(i.Home, readDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	cfg, err := openAt(root, a.dir, mode)
	if err != nil {
		return nil, err
	}
	defer cfg.Close()
	return openAt(cfg, "skills", mode)
}

func status(parent *os.File, skill, cli []byte) string {
	dir, err := openAt(parent, installName, readDir)
	if errors.Is(err, os.ErrNotExist) {
		return "absent"
	}
	if err != nil {
		return "conflict"
	}
	defer dir.Close()
	// An unknown file (even beside an identical SKILL.md) means user-managed.
	entries, err := dir.Readdirnames(3)
	if (err != nil && !errors.Is(err, io.EOF)) || len(entries) != 2 {
		return "conflict"
	}
	for _, name := range entries {
		want := cli
		switch name {
		case skillName:
			want = skill
		case pathName:
		default:
			return "conflict"
		}
		f, err := openAt(dir, name, readFile)
		if errors.Is(err, os.ErrPermission) {
			return "unavailable"
		}
		if err != nil {
			return "conflict"
		}
		if st, err := regular(f); err != nil || st.Size() != int64(len(want)) {
			f.Close()
			return "conflict"
		}
		got, err := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
		f.Close()
		if err != nil || !bytes.Equal(want, got) {
			return "conflict"
		}
	}
	return "installed"
}

func (i Installer) Inspect() Setup {
	skill, err := i.source()
	result := Setup{Ready: err == nil}
	for _, a := range catalog {
		t := Target{ID: a.id, Label: a.label, Status: "unavailable"}
		if filepath.IsAbs(i.Home) {
			t.Destination = filepath.Join(i.Home, a.dir, "skills", installName)
		}
		if result.Ready {
			p, e := i.parent(a, readDir)
			switch {
			case e == nil:
				t.Status = status(p, skill, []byte(i.CLI+"\n"))
				p.Close()
			case errors.Is(e, os.ErrNotExist):
				t.Status = "absent"
			case errors.Is(e, errConflict):
				t.Status = "conflict"
			}
		}
		result.Targets = append(result.Targets, t)
	}
	return result
}

func (i Installer) Install(id string) error {
	var choice *agent
	for n := range catalog {
		if catalog[n].id == id {
			choice = &catalog[n]
			break
		}
	}
	if choice == nil {
		return errors.New("未知 Agent，未写入文件")
	}
	skill, err := i.source()
	if err != nil {
		return err
	}
	cli := []byte(i.CLI + "\n")
	p, err := i.parent(*choice, ensureDir)
	if err != nil {
		return err
	}
	defer p.Close()
	switch status(p, skill, cli) {
	case "installed":
		return nil
	case "absent":
		return stageAndPublish(p, skill, cli, publishNoReplace)
	default:
		return errConflict
	}
}

// Only the random sibling is private scratch space. Never clean up a final
// destination, another attempt's stage, or unknown files left by the user.
func stageAndPublish(p *os.File, skill, cli []byte, publish func(*os.File, *os.File) error) (err error) {
	dir, err := openAt(p, ".envbox-install-"+rand.Text(), newDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	var created []string
	published := false
	defer func() {
		if !published {
			for _, name := range created {
				err = errors.Join(err, removeFile(dir, name))
			}
			err = errors.Join(err, removeStage(p, dir))
		}
	}()
	for _, item := range []struct {
		name string
		data []byte
	}{{pathName, cli}, {skillName, skill}} {
		f, err := openAt(dir, item.name, newFile)
		if err != nil {
			return err
		}
		created = append(created, item.name)
		_, err = f.Write(item.data)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	if err = publish(p, dir); err != nil {
		// The kernel arbitrates the race. Only an exact, complete winner is success.
		switch status(p, skill, cli) {
		case "installed":
			return nil
		case "absent":
			return fmt.Errorf("安装未完成：%w", err)
		default:
			return errConflict
		}
	}
	published = true
	return nil
}
