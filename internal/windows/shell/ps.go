//go:build windows

// Package shell owns the opt-in PowerShell integration, the Windows equivalent of
// the macOS ~/.zshrc hook.
//
// Why it exists at all: a new terminal started from Explorer inherits the updated
// registry environment, but a terminal started from an already-running shell
// inherits the parent process environment and would keep stale values. Dot-sourcing
// %LOCALAPPDATA%\EnvBox\active.ps1 from $PROFILE fixes that case.
//
// The plaintext activation file may only contain enabled, non-sensitive entries.
package shell

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/fsx"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

// Managed markers must stay stable: older files are matched by them.
const (
	MarkerStart = "# >>> EnvBox shell integration >>>"
	MarkerEnd   = "# <<< EnvBox shell integration <<<"
)

// maxProfileBytes guards against pathological profile files.
const maxProfileBytes = 2 * 1024 * 1024

// Status describes the integration state. The JSON names are part of the UI
// contract: shared/ui/assets reads shell.installed and shell.profilePath.
type Status struct {
	Installed         bool   `json:"installed"`
	ProfilePath       string `json:"profilePath"`
	ActivationPath    string `json:"activationPath"`
	HasActiveSnapshot bool   `json:"hasActiveSnapshot"`
	ShellName         string `json:"shellName"`
}

// Integration manages active.ps1 plus the managed block in $PROFILE.
type Integration struct {
	// Dir is the EnvBox config directory (defaults to the per-user config dir).
	Dir string
	// ProfilePath overrides the PowerShell profile location (tests, PowerShell 5 vs 7).
	ProfilePath string
}

// New returns the default integration.
func New() (*Integration, error) {
	dir, err := winsys.ConfigDir()
	if err != nil {
		return nil, err
	}
	return &Integration{Dir: dir}, nil
}

// ActivationPath is where the plaintext snapshot lives.
func (i *Integration) activationPath() string {
	dir := i.Dir
	if dir == "" {
		if resolved, err := winsys.ConfigDir(); err == nil {
			dir = resolved
		}
	}
	return filepath.Join(dir, "active.ps1")
}

// defaultProfilePath prefers PowerShell 7 (Documents\PowerShell) and falls back
// to Windows PowerShell 5.1 (Documents\WindowsPowerShell).
func defaultProfilePath() (string, string) {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		return "", ""
	}
	pwsh7 := filepath.Join(home, "Documents", "PowerShell", "profile.ps1")
	if _, err := os.Stat(filepath.Join(home, "Documents", "PowerShell")); err == nil {
		return pwsh7, "pwsh"
	}
	return filepath.Join(home, "Documents", "WindowsPowerShell", "profile.ps1"), "Windows PowerShell"
}

// resolvedProfilePath returns the profile path and the shell name it belongs to.
func (i *Integration) resolvedProfilePath() (string, string) {
	if i.ProfilePath != "" {
		return i.ProfilePath, "PowerShell"
	}
	return defaultProfilePath()
}

// Status reports the current state.
func (i *Integration) Status() Status {
	profilePath, shellName := i.resolvedProfilePath()
	status := Status{
		ProfilePath:    profilePath,
		ActivationPath: i.activationPath(),
		ShellName:      shellName,
	}
	if data, err := readProfile(profilePath); err == nil {
		block, err := scanProfile(data)
		status.Installed = err == nil && block.start >= 0
	}
	if _, err := os.Stat(status.ActivationPath); err == nil {
		status.HasActiveSnapshot = true
	}
	return status
}

// SyncActivation clears an orphaned snapshot when there is no active profile.
func (i *Integration) SyncActivation(profile *model.EnvProfile) error {
	if profile == nil {
		return i.RemoveActivation()
	}
	return i.WriteActivation(*profile)
}

// WriteActivation replaces active.ps1 with enabled public entries only.
func (i *Integration) WriteActivation(profile model.EnvProfile) error {
	var sb strings.Builder
	sb.WriteString("# EnvBox activation snapshot\r\n")
	sb.WriteString("# Generation: " + profile.Fingerprint()[:12] + "\r\n")
	sb.WriteString("# Updated: " + model.Now().Format("2006-01-02T15:04:05Z07:00") + "\r\n")
	var err error
	for _, v := range profile.PublicVariables() {
		key := v.TrimmedKey()
		if !model.IsValidKey(key) {
			err = errors.New("shell: 变量名不合法，无法生成快照")
			break
		}
		fmt.Fprintf(&sb, "$env:%s = %s\r\n", key, utf8Expression(v.Value))
	}
	if err == nil {
		err = fsx.WriteFileAtomic(i.activationPath(), []byte(sb.String()), 0o600)
	}
	if err != nil {
		// An older snapshot could still contain secrets. Try to unlink it even if
		// the replacement failed; never report a successful refresh.
		if cleanup := i.RemoveActivation(); cleanup != nil {
			return errors.Join(err, fmt.Errorf("shell: 删除旧快照失败：%w", cleanup))
		}
		return err
	}
	return nil
}

// RemoveActivation deletes the snapshot; removing when absent is fine.
func (i *Integration) RemoveActivation() error {
	err := os.Remove(i.activationPath())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Install adds or replaces only the managed block in $PROFILE.
func (i *Integration) Install() error { return i.editProfile(true) }

func (i *Integration) Uninstall() error { return i.editProfile(false) }

func (i *Integration) editProfile(install bool) error {
	path, _ := i.resolvedProfilePath()
	if path == "" {
		if !install {
			return nil
		}
		return errors.New("shell: 找不到用户目录，无法写入 PowerShell 配置")
	}
	text, err := readProfile(path)
	if err != nil {
		return err
	}
	block, err := scanProfile(text)
	if err != nil {
		return err
	}
	next := block.splice(text, i.activationPath(), install)
	if next == text {
		return nil
	}
	if len(next) > maxProfileBytes {
		return fmt.Errorf("shell: 修改后的 $PROFILE 超过 %d 字节", maxProfileBytes)
	}
	if install {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
	}
	return fsx.WriteFileAtomic(path, []byte(next), 0600)
}

func readProfile(path string) (string, error) {
	data, err := fsx.ReadFileLimited(path, maxProfileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if errors.Is(err, fsx.ErrTooLarge) {
		return "", fmt.Errorf("shell: $PROFILE 超过 %d 字节，拒绝修改", maxProfileBytes)
	}
	return string(data), err
}

const utf8BOM = "\xef\xbb\xbf"

// Records ownership of the one separator needed when appending to an unterminated file.
const separatorNote = "# EnvBox: inserted the preceding line ending"

var errMarkers = errors.New("shell: $PROFILE 的 EnvBox 起止标记必须单独成行且只配对一次，未修改原文件")

type profileBlock struct {
	start, end      int // byte offsets, including the closing marker's terminator (if any)
	eol, closingEOL string
	addedSeparator  bool
}

func scanProfile(text string) (profileBlock, error) {
	b := profileBlock{start: -1, end: -1}
	if !utf8.ValidString(text) || strings.IndexByte(text, 0) >= 0 || (len(text) >= 4 && strings.HasPrefix(text, "+/v") && strings.ContainsRune("89+/", rune(text[3]))) {
		return b, errors.New("shell: $PROFILE 不是支持的 UTF-8 文本，未修改原文件；请先另存为 UTF-8")
	}
	pos := 0
	if strings.HasPrefix(text, utf8BOM) {
		pos = len(utf8BOM)
	}
	var firstEOL string
	bodyStart := -1
	for pos < len(text) {
		rest := text[pos:]
		line, eol := rest, ""
		if n := strings.IndexAny(rest, "\r\n"); n >= 0 {
			line = rest[:n]
			eol = rest[n : n+1]
			if strings.HasPrefix(rest[n:], "\r\n") {
				eol = "\r\n"
			}
		}
		next := pos + len(line) + len(eol)
		if firstEOL == "" {
			firstEOL = eol
		}
		switch strings.Trim(line, " \t") {
		case MarkerStart:
			if b.start >= 0 {
				return b, errMarkers
			}
			b.start, b.eol, bodyStart = pos, eol, next
		case MarkerEnd:
			if b.start < 0 || b.end >= 0 {
				return b, errMarkers
			}
			b.end, b.closingEOL = next, eol
		default:
			if pos == bodyStart && line == separatorNote {
				b.addedSeparator = true
			}
		}
		pos = next
	}
	if b.start >= 0 && b.end < 0 {
		return b, errMarkers
	}
	if b.eol == "" {
		b.eol = firstEOL
	}
	if b.eol == "" {
		b.eol = "\r\n"
	}
	return b, nil
}

func (b profileBlock) splice(text, path string, install bool) string {
	if !install {
		if b.start < 0 {
			return text
		}
		prefix := text[:b.start]
		// If other lines have since been appended, keep them on separate lines.
		if b.addedSeparator && b.end == len(text) {
			if strings.HasSuffix(prefix, "\r\n") {
				prefix = prefix[:len(prefix)-2]
			} else if strings.HasSuffix(prefix, "\n") || strings.HasSuffix(prefix, "\r") {
				prefix = prefix[:len(prefix)-1]
			}
		}
		return prefix + text[b.end:]
	}
	var prefix, suffix string
	if b.start >= 0 {
		prefix, suffix = text[:b.start], text[b.end:]
	} else {
		prefix = text
		b.closingEOL = b.eol
		b.addedSeparator = strings.TrimPrefix(text, utf8BOM) != "" && !strings.HasSuffix(text, "\n") && !strings.HasSuffix(text, "\r")
		if b.addedSeparator {
			prefix += b.eol
		}
	}
	body := MarkerStart + b.eol
	if b.addedSeparator {
		body += separatorNote + b.eol
	}
	pathValue := "(" + utf8Expression(path) + ")"
	body += "if ([System.IO.File]::Exists(" + pathValue + ")) { . " + pathValue + " }" + b.eol + MarkerEnd + b.closingEOL
	return prefix + body + suffix
}

// The expression is ASCII on both Windows PowerShell 5.1 and pwsh.
// Only Base64 enters the quoted token; decoding does not evaluate its contents.
func utf8Expression(value string) string {
	return "[System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString([]byte(value)) + "'))"
}
