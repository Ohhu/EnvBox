//go:build windows

package appenv

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

// Run validates and starts exactly argv, with no intermediate shell. The selected
// value, if any, is written to an anonymous pipe after StartProcess succeeds.
func (p *Provider) Run(argv []string, options ExecuteOptions, stdin, stdout, stderr *os.File) (int, error) {
	if len(argv) == 0 || argv[0] == "" {
		return 1, errors.New("appenv: 缺少目标程序")
	}
	payload, err := p.load()
	if err != nil {
		return 1, err
	}
	active := payload.ActiveProfile()
	input, err := selectInput(active, options.SecretStdin)
	if err != nil {
		return 1, err
	}
	var registry []winsys.EnvEntry
	var machinePath *winsys.EnvEntry
	if options.Login {
		registry, err = p.registry()
		if err != nil {
			return 1, fmt.Errorf("appenv: 读取用户环境失败：%w", err)
		}
		if p.machinePath != nil {
			machinePath, err = p.machinePath()
			if err != nil {
				return 1, fmt.Errorf("appenv: 读取系统 PATH 失败：%w", err)
			}
		}
	}
	env := childEnvironment(payload, active, p.inherited(), registry, machinePath)
	path, err := programPath(argv[0], env)
	if err != nil {
		return 1, err
	}
	block := make([]string, 0, len(env))
	for name := range env {
		block = append(block, name)
	}
	sort.Strings(block) // Windows specifies ordering by name, not by name=value.
	for i, name := range block {
		block[i] = name + "=" + env[name]
	}

	var r, w *os.File
	if input != nil {
		r, w, err = os.Pipe()
		if err != nil {
			return 1, err
		}
		stdin = r
	}
	// os/exec silently restores the parent's SYSTEMROOT when missing, even if it
	// was a managed secret. StartProcess accepts the exact non-nil environment.
	proc, err := os.StartProcess(path, argv, &os.ProcAttr{Env: block, Files: []*os.File{stdin, stdout, stderr}})
	if r != nil {
		_ = r.Close()
	}
	if err != nil {
		if w != nil {
			_ = w.Close()
		}
		return 1, err
	}
	var written chan error
	if input != nil {
		written = make(chan error, 1)
		go func() {
			_, err := w.WriteString(*input)
			_ = w.Close() // deliver EOF, including for an empty secret
			written <- err
		}()
	}
	state, err := proc.Wait()
	if written != nil {
		// A target can exit without consuming stdin, or leave descendants holding
		// its read handle. Do not leave the broker blocked writing to them.
		_ = w.Close()
		if writeErr := <-written; writeErr != nil && err == nil && state.Success() {
			return 1, errors.New("appenv: 未能将完整输入写入目标程序")
		}
	}
	if err != nil {
		return 1, err
	}
	return state.ExitCode(), nil
}

// Resolve in the child's clean PATH/PATHEXT. Looking up against the broker's PATH
// instead can send stdin to a different program with the same name. A relative
// directory must be explicitly in argv[0], never implicit in a PATH search.
func programPath(name string, env map[string]string) (string, error) {
	ext := env["PATHEXT"]
	if ext == "" {
		ext = ".COM;.EXE;.BAT;.CMD"
	}
	exts := strings.Split(ext, ";")
	match := func(base string) (string, bool) {
		exists := func(path string) bool { info, err := os.Stat(path); return err == nil && info.Mode().IsRegular() }
		if filepath.Ext(base) != "" && exists(base) {
			return base, true
		}
		for _, e := range exts {
			if e == "" || strings.ContainsAny(e, ":\\/") {
				continue
			}
			path := base + "." + strings.TrimPrefix(e, ".")
			if exists(path) {
				return path, true
			}
		}
		return "", false
	}
	if strings.ContainsAny(name, ":\\/") {
		path, err := filepath.Abs(name)
		if err != nil {
			return "", err
		}
		if found, ok := match(path); ok {
			return found, nil
		}
	} else {
		for _, dir := range filepath.SplitList(env["PATH"]) {
			if !filepath.IsAbs(dir) {
				continue
			}
			if found, ok := match(filepath.Join(dir, name)); ok {
				return found, nil
			}
		}
	}
	return "", errors.New("appenv: 找不到指定的可执行程序")
}
