//go:build windows

// Package appenv prepares a direct child process from one active vault snapshot.
package appenv

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

// Secret rows contain only name and isSecret; even an empty public value has a length.
type VarDescription struct {
	Name        string `json:"name"`
	IsSecret    bool   `json:"isSecret"`
	Length      *int   `json:"length,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type Description struct {
	Available  bool             `json:"available"`
	Generation string           `json:"generation"`
	Profile    string           `json:"profile,omitempty"`
	Count      int              `json:"count"`
	Vars       []VarDescription `json:"vars"`
	Missing    []string         `json:"missing"`
}

type Provider struct {
	load        func() (*model.VaultPayload, error)
	inherited   func() []string
	registry    func() ([]winsys.EnvEntry, error)
	machinePath func() (*winsys.EnvEntry, error)
}

func NewProvider() (*Provider, error) {
	store, err := vault.NewStore()
	if err != nil {
		return nil, err
	}
	return &Provider{load: store.Load, inherited: os.Environ, registry: winsys.NewConfigurableEnvStore().ListRaw, machinePath: winsys.MachinePath}, nil
}

func (p *Provider) Describe(keys []string) (*Description, error) {
	payload, err := p.load()
	if err != nil {
		return nil, err
	}
	profile := payload.ActiveProfile()
	d := &Description{Vars: []VarDescription{}, Missing: []string{}}
	if profile == nil {
		d.Missing = append(d.Missing, keys...)
		return d, nil
	}
	d.Available, d.Profile = true, profile.Name
	// Never report an old AppliedFingerprint: legacy builds hashed sensitive values.
	d.Generation = profile.Fingerprint()[:12]
	selected := make(map[string]bool, len(keys))
	for _, key := range keys {
		selected[strings.ToUpper(key)] = true
	}
	found := make(map[string]bool, len(keys))
	for _, v := range profile.EnabledVariables() {
		name := v.TrimmedKey()
		upper := strings.ToUpper(name)
		if len(selected) != 0 && !selected[upper] {
			continue
		}
		found[upper] = true
		row := VarDescription{Name: name, IsSecret: v.IsSecret}
		if !v.IsSecret {
			length := len(v.Value)
			sum := sha256.Sum256([]byte(v.Value))
			row.Length, row.Fingerprint = &length, "sha256:"+hex.EncodeToString(sum[:8])
		}
		d.Vars = append(d.Vars, row)
	}
	sort.Slice(d.Vars, func(i, j int) bool { return d.Vars[i].Name < d.Vars[j].Name })
	d.Count = len(d.Vars)
	for _, key := range keys {
		if !found[strings.ToUpper(key)] {
			d.Missing = append(d.Missing, key)
		}
	}
	return d, nil
}

type ExecuteOptions struct {
	Login       bool
	SecretStdin *string // nil inherits the caller's stdin; an empty selected value is still piped.
}

// selectInput is private: there is no plaintext getter on the provider.
func selectInput(profile *model.EnvProfile, key *string) (*string, error) {
	if profile == nil {
		return nil, errors.New("appenv: 请先激活配置")
	}
	if key == nil {
		return nil, nil
	}
	if !model.IsValidKey(*key) {
		return nil, errors.New("appenv: --secret-stdin 需要一个变量名")
	}
	for i := range profile.Variables {
		v := &profile.Variables[i]
		if strings.EqualFold(v.TrimmedKey(), *key) && v.IsSecret && v.IsEnabled {
			return &v.Value, nil
		}
	}
	return nil, errors.New("appenv: 激活配置中没有指定的已启用敏感项")
}

// childEnvironment strips by ownership/name, not by guessing values. Other profiles'
// public variables can belong to the caller unless a previous activation actually owned them.
func childEnvironment(payload *model.VaultPayload, active *model.EnvProfile, inherited []string, registry []winsys.EnvEntry, machinePath *winsys.EnvEntry) map[string]string {
	managed := make(map[string]bool)
	for _, name := range payload.AppliedKeys {
		managed[strings.ToUpper(name)] = true
	}
	for _, profile := range payload.Profiles {
		for _, v := range profile.Variables {
			if v.IsSecret || profile.ID == active.ID {
				managed[strings.ToUpper(v.TrimmedKey())] = true
			}
		}
	}
	env := make(map[string]string, len(inherited))
	for _, entry := range inherited {
		if entry == "" {
			continue
		}
		// Windows also passes drive-directory entries of the form =C:=C:\dir.
		i := strings.IndexByte(entry[1:], '=') + 1
		if i == 0 {
			continue
		}
		name := strings.ToUpper(entry[:i])
		if !managed[name] {
			env[name] = entry[i+1:]
		}
	}
	for _, v := range active.PublicVariables() {
		env[strings.ToUpper(v.TrimmedKey())] = v.Value
	}
	// Make all fresh REG_SZ values visible before expanding anything. Never expand
	// against the broker's original environment or the registry reader's Expanded field.
	var userPath *winsys.EnvEntry
	for i := range registry {
		entry := &registry[i]
		name := strings.ToUpper(entry.Name)
		if name == "" || managed[name] {
			continue
		}
		if name == "PATH" && (entry.Type == winsys.RegSZ || entry.Type == winsys.RegExpandSZ) {
			userPath = entry
			continue
		}
		if entry.Type == winsys.RegSZ {
			env[name] = entry.Value
		}
	}
	expanded := func(entry *winsys.EnvEntry) string {
		if entry.Type == winsys.RegExpandSZ {
			return expandRegistryValue(entry.Value, env)
		}
		return entry.Value
	}
	if !managed["PATH"] && (machinePath != nil || userPath != nil) {
		delete(env, "PATH") // the inherited value already mixed old user and system paths
		if machinePath != nil {
			env["PATH"] = expanded(machinePath)
		}
		if userPath != nil {
			user := expanded(userPath)
			if env["PATH"] != "" && user != "" {
				env["PATH"] += ";"
			}
			env["PATH"] += user
		}
	}
	login := make(map[string]string)
	for i := range registry {
		entry := &registry[i]
		name := strings.ToUpper(entry.Name)
		if name != "" && name != "PATH" && !managed[name] && entry.Type == winsys.RegExpandSZ {
			login[name] = expanded(entry)
		}
	}
	for name, value := range login {
		env[name] = value
	}
	return env
}

// Unresolved %NAME% references stay literal, as in ExpandEnvironmentStringsW.
func expandRegistryValue(value string, env map[string]string) string {
	var b strings.Builder
	for {
		before, after, ok := strings.Cut(value, "%")
		if !ok {
			b.WriteString(value)
			break
		}
		name, rest, closed := strings.Cut(after, "%")
		if !closed {
			b.WriteString(value)
			break
		}
		b.WriteString(before)
		if v, exists := env[strings.ToUpper(name)]; exists {
			b.WriteString(v)
		} else {
			b.WriteString("%" + name + "%")
		}
		value = rest
	}
	return b.String()
}
