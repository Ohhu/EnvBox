//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/core/portable"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
)

func readImportPassword(r io.Reader) (string, error) {
	// The archive accepts at most 1024 Unicode characters. Allow a pipe's CRLF
	// plus one byte to distinguish overflow without reading an unbounded stream.
	const maxBytes = 1024 * utf8.UTFMax
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+3))
	defer clear(raw)
	if err != nil {
		return "", errors.New("无法从 stdin 读取密码")
	}
	b := raw
	if bytes.HasSuffix(b, []byte("\n")) {
		b = bytes.TrimSuffix(b[:len(b)-1], []byte("\r"))
	}
	if len(b) == 0 {
		return "", errors.New("stdin 未提供密码")
	}
	if len(b) > maxBytes {
		return "", errors.New("密码过长")
	}
	if !utf8.Valid(b) {
		return "", errors.New("stdin 密码必须是 UTF-8 文本")
	}
	return string(b), nil
}

func cmdImport(o importOptions, in io.Reader, out io.Writer, merge func([]model.EnvProfile) error) error {
	password := o.password
	if o.stdin {
		var err error
		password, err = readImportPassword(in)
		if err != nil {
			return err
		}
	}
	archive, err := portable.ImportFile(o.path, password)
	if err == nil {
		err = merge(archive.Profiles)
	} else {
		// PathError includes the raw positional argument, which may be a pasted password.
		var pathErr *os.PathError
		switch {
		case errors.Is(err, os.ErrNotExist):
			err = errors.New("找不到导入文件，请检查路径")
		case errors.Is(err, os.ErrPermission):
			err = errors.New("没有权限读取导入文件")
		case errors.As(err, &pathErr):
			err = errors.New("无法读取导入文件，请检查路径和权限")
		}
	}
	if err != nil {
		// Archive validation and conflict errors may include user-supplied names.
		if password != "" && strings.Contains(err.Error(), password) {
			return errors.New("导入失败（错误详情含密码，已隐藏）")
		}
		return err
	}
	_, err = fmt.Fprintf(out, "已导入 %d 个配置\n", len(archive.Profiles))
	return err
}

func appendToVault(incoming []model.EnvProfile) error {
	store, err := vault.NewStore()
	if err != nil {
		return fmt.Errorf("初始化配置库失败：%w", err)
	}
	payload, err := store.Load()
	if err != nil {
		return fmt.Errorf("读取配置库失败：%w", err)
	}
	if err = checkImportConflicts(payload.Profiles, incoming); err != nil {
		return err
	}
	payload.Profiles = append(payload.Profiles, incoming...)
	if err = store.Save(payload); err != nil {
		return fmt.Errorf("写入配置库失败：%w", err)
	}
	return nil
}

func checkImportConflicts(existing, incoming []model.EnvProfile) error {
	ids := make(map[string]string, len(existing))
	names := make(map[string]bool, len(existing))
	for _, p := range existing {
		name := strings.TrimSpace(p.Name)
		ids[strings.ToLower(p.ID)] = name
		names[strings.ToLower(name)] = true
	}
	for _, p := range incoming {
		name, id := strings.TrimSpace(p.Name), strings.ToLower(p.ID)
		if other, found := ids[id]; found {
			return fmt.Errorf("配置「%s」与「%s」的 ID 相同，改名不会改变 ID。要保留两份，请在导出端新建不同名称的配置，复制变量后重新导出", name, other)
		}
		if names[strings.ToLower(name)] {
			return fmt.Errorf("配置名「%s」已存在。请给本地配置改名，或给导出端的配置改名后重新导出", name)
		}
		ids[id] = name
		names[strings.ToLower(name)] = true
	}
	return nil
}
