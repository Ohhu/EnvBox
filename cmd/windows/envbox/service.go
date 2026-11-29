//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Ohhu/EnvBox/internal/core/agentskill"
	"github.com/Ohhu/EnvBox/internal/core/apperr"
	"github.com/Ohhu/EnvBox/internal/core/buildinfo"
	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/core/portable"
	"github.com/Ohhu/EnvBox/internal/windows/apply"
	"github.com/Ohhu/EnvBox/internal/windows/settings"
	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/update"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
)

// App is the single service the frontend talks to. Everything travels through
// Dispatch with a JSON payload so the binding surface stays two methods wide.
type App struct {
	setMenuState func(menuState)
	agentMu      sync.Mutex
	// vaultMu serialises vault read-modify-write cycles: the JSON API serves
	// requests concurrently and every profile mutation is load → edit → save.
	// Long operations (update download, installer launch) stay outside it so the
	// UI can still read state while they run.
	vaultMu sync.Mutex
	store   *vault.Store
	env     envStore
	shell   *shell.Integration
	notify  func(string)

	// dialog opens the native "choose a file" dialog. It is a field so tests can
	// answer without a window, and nil means "this host cannot pick files".
	dialog func() (string, error)
	// pickMu guards the file chosen for import. The path never leaves the host:
	// the page learns its name and size, and import reads what was picked.
	pickMu          sync.Mutex
	pendingImport   string
	pendingImportAt time.Time
}

// envStore is the slice of the user environment the service needs. Keeping it
// behind an interface lets tests exercise apply/delete without writing HKCU.
type envStore interface {
	apply.EnvWriter
	List() ([]winsys.EnvEntry, error)
}

// NewApp wires the service.
func NewApp(notify func(string)) (*App, error) {
	store, err := vault.NewStore()
	if err != nil {
		return nil, err
	}
	integration, err := shell.New()
	if err != nil {
		return nil, err
	}
	return &App{store: store, env: winsys.NewConfigurableEnvStore(), shell: integration, notify: notify}, nil
}

// SetFilePicker wires the native file dialog the import flow uses.
func (a *App) SetFilePicker(pick func() (string, error)) { a.dialog = pick }

// maskedValue is what the list view shows for a secret. Posting it back must be
// read as "unchanged", not "replace the secret with bullets".
const maskedValue = "••••••••"

// ProfileView is one profile row.
type ProfileView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Note      string    `json:"note"`
	Tint      string    `json:"tint"`
	Symbol    string    `json:"symbol"`
	Variables []VarView `json:"variables"`
	Secrets   int       `json:"secrets"`
	Enabled   int       `json:"enabled"`
	Active    bool      `json:"active"`
	// UpdatedAt lets both UIs render the same "last modified" stat; the macOS
	// side already carries it on EnvProfile.
	UpdatedAt string `json:"updatedAt"`
}

// VarView is one variable row. Secret values are masked unless reveal is asked for.
type VarView struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	Value   string `json:"value"`
	Masked  bool   `json:"masked"`
	Enabled bool   `json:"enabled"`
	Secret  bool   `json:"secret"`
	Note    string `json:"note"`
}

// SystemVariable is one entry of the live user environment.
type SystemVariable struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Kind      string `json:"kind"`
	Sensitive bool   `json:"sensitive"`
	Applied   bool   `json:"applied"`
}

// SettingsView is the editable settings payload.
type SettingsView struct {
	HideRestartHint bool   `json:"hideRestartHint"`
	Check           string `json:"check"`
	SkippedVersion  string `json:"skippedVersion"`
	LastCheckAt     string `json:"lastCheckAt"`
	LastResult      string `json:"lastResult"`
}

// UpdateView describes the updater state shown in the UI.
type UpdateView struct {
	HTMLURL   string `json:"htmlUrl,omitempty"`
	Current   string `json:"current"`
	Available string `json:"available,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Pending   string `json:"pending,omitempty"`
	// PendingError reports an unreadable handoff record; without it the install
	// button would just vanish.
	PendingError string `json:"pendingError,omitempty"`
	Signing      bool   `json:"signing"`
	CanInstall   bool   `json:"canInstall"`
}

// StateView is everything the first render needs.
type StateView struct {
	Version          string           `json:"version"`
	Channel          string           `json:"channel"`
	Installed        bool             `json:"installed"`
	Profiles         []ProfileView    `json:"profiles"`
	ActiveID         string           `json:"activeId"`
	ActiveNeedsApply bool             `json:"activeNeedsApply,omitempty"`
	AppliedKeys      []string         `json:"appliedKeys"`
	System           []SystemVariable `json:"system"`
	Settings         SettingsView     `json:"settings"`
	Update           UpdateView       `json:"update"`
	Shell            shell.Status     `json:"shell"`
	Autostart        AutostartView    `json:"autostart"`
	CLIPath          string           `json:"cliPath"`
	SkillPath        string           `json:"skillPath"`
	Warning          string           `json:"warning,omitempty"`
}

// AutostartView reports the startup entry.
type AutostartView struct {
	Enabled bool   `json:"enabled"`
	Command string `json:"command,omitempty"`
}

// Payload is what Dispatch returns to the frontend.
type Payload struct {
	AgentSetup *agentskill.Setup `json:"agentSetup,omitempty"`
	OK         bool              `json:"ok"`
	Message    string            `json:"message,omitempty"`
	Warning    bool              `json:"warning,omitempty"`
	// Value carries one plaintext answer (reveal) to a caller that asked for it
	// by id, so /api/state can keep secrets masked.
	Value string     `json:"value,omitempty"`
	State *StateView `json:"state,omitempty"`
	// Pick reports the file the dialog returned, for the import password sheet.
	Pick *ImportPick `json:"pick,omitempty"`
	// Focus is the profile the UI should select once the action finishes.
	Focus string `json:"focus,omitempty"`
}

// State collects the full UI state under the service lock.
func (a *App) State() (*StateView, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	return a.stateLocked()
}

func (a *App) stateLocked() (*StateView, error) {
	payload, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	entries, envErr := a.env.List()
	state := &StateView{
		Version:     buildinfo.Version,
		Channel:     buildinfo.Channel,
		Installed:   winsys.IsInstalled(),
		Profiles:    make([]ProfileView, 0, len(payload.Profiles)),
		AppliedKeys: append(make([]string, 0, len(payload.AppliedKeys)), payload.AppliedKeys...),
		System:      systemVariables(entries, payload),
		Settings:    settingsView(settings.Load()),
		Update:      updateView(buildinfo.Version),
		Shell:       a.shell.Status(),
		CLIPath:     installedPath("bin", "envbox.exe"),
		SkillPath:   installedPath("skills", "envbox", "SKILL.md"),
	}
	if retired, _ := retiredKeys(payload); len(retired) > 0 {
		state.Warning = "上次发布的变量尚未完全撤回，请重新应用或停用配置。"
	}
	if envErr != nil {
		state.Warning = "无法读取用户环境变量：" + apperr.User(envErr)
	}
	if payload.ActiveProfileID != nil {
		state.ActiveID = *payload.ActiveProfileID
	}
	if active := payload.ActiveProfile(); active != nil {
		state.ActiveNeedsApply = payload.AppliedFingerprint == nil || *payload.AppliedFingerprint != active.Fingerprint()
	}
	for _, profile := range payload.Profiles {
		state.Profiles = append(state.Profiles, toProfileView(profile, profile.ID == state.ActiveID))
	}
	sort.Slice(state.Profiles, func(i, j int) bool { return state.Profiles[i].Name < state.Profiles[j].Name })

	switch command, ok, err := winsys.NewUserAutostart().Current(); {
	case err != nil:
		if state.Warning == "" {
			state.Warning = "无法读取开机启动项：" + apperr.User(err)
		}
	case ok:
		state.Autostart = AutostartView{Enabled: true, Command: command}
	}
	return state, nil
}

// retiredKeys never includes a key merely because a profile happens to name it:
// only keys recorded as published by EnvBox can be removed from HKCU.
func retiredKeys(payload *model.VaultPayload) (retired, keep []string) {
	active := payload.ActiveProfile()
	if active == nil {
		return nil, payload.AppliedKeys
	}
	public := make(map[string]bool)
	for _, v := range active.PublicVariables() {
		public[strings.ToUpper(v.TrimmedKey())] = true
	}
	for _, name := range payload.AppliedKeys {
		if public[strings.ToUpper(name)] {
			keep = append(keep, name)
		} else {
			retired = append(retired, name)
		}
	}
	return retired, keep
}

func (a *App) cleanLegacyEnvironment() error {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	// Old helpers default to denied when this opt-in policy is absent.
	if err := os.Remove(filepath.Join(filepath.Dir(a.store.Path), "mcp.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法撤销旧 MCP 策略：%w", err)
	}
	return a.store.WithWriteLock(a.withdrawRetiredKeys)
}

// Re-read ownership under the same lock as CLI apply before changing the registry or snapshot.
func (a *App) withdrawRetiredKeys(store *vault.Store) error {
	payload, err := store.Load()
	if err != nil {
		return err
	}
	if payload.ActiveProfile() == nil {
		return a.shell.RemoveActivation()
	}
	retired, keep := retiredKeys(payload)
	if len(retired) == 0 {
		return nil
	}
	// A locked snapshot must not prevent revoking an owned registry value (or vice versa).
	snapshotErr := a.shell.RemoveActivation()
	_, envErr := a.env.Remove(retired)
	if err := errors.Join(snapshotErr, envErr); err != nil {
		return err
	}
	if broadcast := winsys.Broadcaster(); broadcast != nil {
		if err := broadcast(); err != nil {
			return err
		}
	}
	payload.AppliedKeys = keep
	payload.AppliedFingerprint = nil
	return store.Save(payload)
}

// StartupMaintenance runs once at launch: it retires a finished update record
// and deletes staged installers. Keeping it out of State() means reads stay free
// of side effects and the error is reported instead of swallowed.
func (a *App) StartupMaintenance() error {
	if err := a.cleanLegacyEnvironment(); err != nil {
		return err
	}
	pending, err := update.ReadPending()
	if err != nil {
		return err
	}
	if pending == nil {
		return nil
	}
	// A record older than the running version means the update already happened
	// (or a newer build was installed by hand); retire it either way.
	order, err := update.CompareVersions(pending.To, buildinfo.Version)
	if err != nil {
		// Keep the record: a malformed version must not delete a verified installer.
		return fmt.Errorf("待安装版本无法解析（%s）：%w", pending.To, err)
	}
	if order > 0 {
		return nil
	}
	// Prune first: if it fails the record stays and the next launch retries.
	if err := update.PruneStaged(pending.Path); err != nil {
		return err
	}
	return update.ClearPending()
}

// AutoCheckIfDue performs the background check promised by the settings page.
// It is silent by design: failures land in update.lastResult and the UI shows
// them the next time the update card is opened.
func (a *App) AutoCheckIfDue() {
	if !winsys.IsInstalled() {
		return
	}
	current := settings.Load()
	if current.Update.Check == settings.CheckOff || !current.Update.DueForCheck(time.Now()) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, _ = update.NewService().Check(ctx)
}

// Dispatch runs one UI action. The frontend sends {action, payload} and gets a
// Payload back; unknown actions are rejected instead of silently ignored.
func (a *App) Dispatch(action string, rawPayload string) (*Payload, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	switch action {
	case "menu-state":
		var flags menuState
		if err := decode(rawPayload, &flags); err != nil {
			return &Payload{Message: userMessage(err)}, nil
		}
		if a.setMenuState != nil {
			a.setMenuState(flags)
		}
		return &Payload{OK: true}, nil
	case "agent-status", "install-agent-skill":
		a.agentMu.Lock()
		defer a.agentMu.Unlock()
		home, _ := os.UserHomeDir()
		installer := agentskill.Installer{Home: home, CLI: installedPath("bin", "envbox.exe"), Skill: installedPath("skills", "envbox", "SKILL.md")}
		result := &Payload{OK: true}
		if action == "install-agent-skill" {
			var args struct {
				Agent string `json:"agent"`
			}
			err := decode(rawPayload, &args)
			if err == nil {
				err = installer.Install(args.Agent)
			}
			if err != nil {
				result.OK = false
				result.Message = userMessage(err)
			} else {
				result.Message = "Skill 已安装，请在 Agent 中开启新会话。"
			}
		}
		setup := installer.Inspect()
		result.AgentSetup = &setup
		return result, nil
	case "apply":
		return a.applyProfile(rawPayload)
	case "deactivate":
		return a.deactivate()
	case "save-profile":
		return a.saveProfile(rawPayload)
	case "delete-profile":
		return a.deleteProfile(rawPayload)
	case "save-settings":
		return a.saveSettings(rawPayload)
	case "set-autostart":
		return a.setAutostart(rawPayload)
	case "shell-install", "shell-uninstall":
		return a.shellAction(action)
	case "update-check":
		return a.updateCheck(ctx)
	case "update-download":
		return a.updateDownload(ctx)
	case "update-install":
		return a.updateInstall()
	case "export":
		return a.exportProfiles(rawPayload)
	case "duplicate-profile":
		return a.duplicateProfile(rawPayload)
	case "import-pick":
		return a.pickImport()
	case "import":
		return a.importArchive(rawPayload)
	case "copy":
		return a.copyText(rawPayload)
	case "reveal":
		return a.revealVariable(rawPayload)
	default:
		return &Payload{OK: false, Message: "未知操作：" + action}, nil
	}
}

func (a *App) respond(message any) (*Payload, error) {
	state, err := a.State()
	if err != nil {
		return &Payload{OK: false, Message: userMessage(err)}, nil
	}
	payload := &Payload{OK: true, State: state}
	if msg, ok := message.(string); ok {
		payload.Message = msg
	}
	return payload, nil
}

// respondLocked is respond for callers that already hold vaultMu.
func (a *App) respondLocked(message any) (*Payload, error) {
	state, err := a.stateLocked()
	if err != nil {
		return &Payload{OK: false, Message: apperr.User(err)}, nil
	}
	payload := &Payload{OK: true, State: state}
	if msg, ok := message.(string); ok {
		payload.Message = msg
	}
	return payload, nil
}

func (a *App) fail(err error) (*Payload, error) {
	return &Payload{OK: false, Message: userMessage(err)}, nil
}

func findProfileByID(payload *model.VaultPayload, id string) *model.EnvProfile {
	for i := range payload.Profiles {
		if payload.Profiles[i].ID == id {
			return &payload.Profiles[i]
		}
	}
	return nil
}

// userMessage drops internal package prefixes before the UI shows them.
func userMessage(err error) string { return apperr.User(err) }

func (a *App) applyProfile(raw string) (*Payload, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	var request struct {
		ID string `json:"id"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	service := &apply.Service{
		Store:     a.store,
		Env:       a.env,
		Broadcast: winsys.Broadcaster(),
		Shell:     a.shell,
	}
	report, err := service.Activate(request.ID)
	if err != nil {
		// A failed switch can invalidate the old profile's fingerprint. Refresh the
		// UI even on failure, rather than showing the last successful state until reload.
		state, _ := a.stateLocked()
		return &Payload{OK: false, Message: userMessage(err), State: state}, nil
	}
	message := fmt.Sprintf("已应用 %s（%d 个变量）", report.Profile, len(report.Applied))
	if len(report.Warnings) > 0 {
		message += "；" + strings.Join(report.Warnings, "；")
	}
	return a.respondLocked(message)
}

func (a *App) deactivate() (*Payload, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	service := &apply.Service{Store: a.store, Env: a.env, Broadcast: winsys.Broadcaster(), Shell: a.shell}
	report, err := service.Deactivate()
	if err != nil {
		return a.fail(err)
	}
	message := fmt.Sprintf("已移除 %d 个变量", len(report.Stale))
	if len(report.Warnings) > 0 {
		message += "；" + strings.Join(report.Warnings, "；")
	}
	return a.respondLocked(message)
}

func (a *App) saveProfile(raw string) (*Payload, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	var request struct {
		Profile ProfileView `json:"profile"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	// The CLI can switch profiles too. Check ownership and publish under the same
	// cross-process lock; a save must never switch an inactive profile back on.
	message := "配置已保存"
	var warning bool
	err := a.store.WithWriteLock(func(store *vault.Store) error {
		payload, err := store.Load()
		if err != nil {
			return err
		}
		existing := findProfileByID(payload, request.Profile.ID)
		if request.Profile.ID != "" && (existing == nil || (request.Profile.UpdatedAt != "" && request.Profile.UpdatedAt != existing.UpdatedAt.ISO8601())) {
			return vault.ErrConflict
		}
		profile, err := profileFromEditor(request.Profile, existing)
		if err != nil {
			return err
		}
		publish := payload.ActiveProfileID != nil && *payload.ActiveProfileID == profile.ID && existing != nil && existing.Fingerprint() != profile.Fingerprint()
		if publish {
			payload.AppliedFingerprint = nil // Pending until Activate records the actual published projection.
		}
		if existing != nil {
			*existing = profile
		} else {
			payload.Profiles = append(payload.Profiles, profile)
		}
		if err := store.Save(payload); err != nil {
			return err
		}
		if publish {
			service := &apply.Service{Store: store, Env: a.env, Broadcast: winsys.Broadcaster(), Shell: a.shell}
			report, err := service.Activate(profile.ID)
			if err != nil {
				// Even if publication failed, try to withdraw any previously public
				// entries that are now private or disabled.
				err = errors.Join(err, a.withdrawRetiredKeys(store))
				message, warning = "配置已保存，但未能同步到本机。请重试应用："+userMessage(err), true
			} else if len(report.Warnings) > 0 {
				message, warning = "配置已同步；"+strings.Join(report.Warnings, "；"), true
			} else {
				message = "已保存并同步到本机"
			}
		}
		return nil
	})
	if err != nil {
		return a.fail(err)
	}
	result, err := a.respondLocked(message)
	result.Warning = warning
	return result, err
}

func profileFromEditor(view ProfileView, existing *model.EnvProfile) (model.EnvProfile, error) {
	profile := model.EnvProfile{
		ID:        view.ID,
		Name:      view.Name,
		Note:      view.Note,
		Tint:      view.Tint,
		Symbol:    view.Symbol,
		UpdatedAt: model.Now(),
	}
	if existing == nil {
		profile.ID = newID()
		profile.CreatedAt = model.Now()
	} else {
		profile.CreatedAt = existing.CreatedAt
	}
	for _, variable := range view.Variables {
		profile.Variables = append(profile.Variables, model.EnvVariable{
			ID:        choose(variable.ID, newID()),
			Key:       variable.Key,
			Value:     variable.Value,
			IsEnabled: variable.Enabled,
			IsSecret:  variable.Secret,
			Note:      variable.Note,
		})
	}

	// Trim names, notes, variable keys and fill default styling once, so the
	// vault never stores whitespace the UI would then have to render.
	profile = profile.Normalized()

	// The list view masks secret values and the editor posts that object back,
	// so a masked value means "unchanged", not "overwrite the secret with bullets".
	previous := make(map[string]string)
	if existing != nil {
		for _, variable := range existing.Variables {
			previous[variable.ID] = variable.Value
		}
	}
	for i := range profile.Variables {
		variable := &profile.Variables[i]
		if variable.Value != maskedValue {
			continue
		}
		original, ok := previous[variable.ID]
		if !ok {
			return model.EnvProfile{}, fmt.Errorf("变量 %s 的原值已不可用，请重新输入", variable.Key)
		}
		variable.Value = original
	}

	return profile, nil
}

func (a *App) deleteProfile(raw string) (*Payload, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	var request struct {
		ID string `json:"id"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	err := a.store.WithWriteLock(func(store *vault.Store) error {
		payload, err := store.Load()
		if err != nil {
			return err
		}
		// Deleting the active profile must clean the machine too: leaving the keys
		// behind would keep variables no profile owns, and the UI would still count
		// them as written by EnvBox.
		if payload.ActiveProfileID != nil && *payload.ActiveProfileID == request.ID {
			service := &apply.Service{Store: store, Env: a.env, Broadcast: winsys.Broadcaster(), Shell: a.shell}
			if _, err := service.Deactivate(); err != nil {
				return err
			}
			if payload, err = store.Load(); err != nil {
				return err
			}
		}
		kept := make([]model.EnvProfile, 0, len(payload.Profiles))
		for _, profile := range payload.Profiles {
			if profile.ID != request.ID {
				kept = append(kept, profile)
			}
		}
		if len(kept) == len(payload.Profiles) {
			return errors.New("找不到要删除的配置")
		}
		payload.Profiles = kept
		if payload.ActiveProfileID != nil && *payload.ActiveProfileID == request.ID {
			payload.ActiveProfileID = nil
		}
		return store.Save(payload)
	})
	if err != nil {
		return a.fail(err)
	}
	return a.respondLocked("配置已删除")
}

func (a *App) saveSettings(raw string) (*Payload, error) {
	// Pointer fields distinguish "not provided" from "clear it": a client that
	// only sends {"check":"off"} must not reset unrelated settings.
	var request struct {
		Check           *string `json:"check"`
		SkippedVersion  *string `json:"skippedVersion"`
		HideRestartHint *bool   `json:"hideRestartHint"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	err := settings.Mutate(func(current *settings.Settings) error {
		if request.HideRestartHint != nil {
			current.HideRestartHint = *request.HideRestartHint
		}
		if request.Check != nil {
			current.Update.Check = settings.NormalizeCheck(*request.Check)
		}
		if request.SkippedVersion != nil {
			current.Update.SkippedVersion = *request.SkippedVersion
		}
		return nil
	})
	if err != nil {
		return a.fail(err)
	}
	return a.respond("设置已保存")
}

func (a *App) setAutostart(raw string) (*Payload, error) {
	var request struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	auto := winsys.NewUserAutostart()
	if !request.Enabled {
		if err := auto.Disable(); err != nil {
			return a.fail(err)
		}
		return a.respond("已关闭开机启动")
	}
	exe, err := winsys.ExecutablePath()
	if err != nil {
		return a.fail(err)
	}
	if err := auto.Enable(exe); err != nil {
		return a.fail(err)
	}
	return a.respond("已开启开机启动")
}

func (a *App) shellAction(action string) (*Payload, error) {
	// Writes active.ps1, which applyProfile also writes; both must hold the lock.
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	message := "已移除 PowerShell 集成"
	err := a.store.WithWriteLock(func(store *vault.Store) error {
		if action != "shell-install" {
			return errors.Join(a.shell.Uninstall(), a.shell.RemoveActivation())
		}
		payload, err := store.Load()
		if err != nil {
			return err
		}
		if err := a.shell.SyncActivation(payload.ActiveProfile()); err != nil {
			return err
		}
		message = "已安装 PowerShell 集成"
		return a.shell.Install()
	})
	if err != nil {
		return a.fail(err)
	}
	return a.respondLocked(message)
}

// secretClipboardTTL matches the macOS app: a secret stays on the clipboard
// long enough to paste it, then goes away on its own.
const secretClipboardTTL = 45 * time.Second

// copyText owns the clipboard on the host side. Doing it here rather than with
// navigator.clipboard lets a secret carry the clipboard formats that keep it out
// of history and cloud sync before any other app can read it.
func (a *App) copyText(raw string) (*Payload, error) {
	var request struct {
		Value     string `json:"value"`
		Sensitive bool   `json:"sensitive"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	if request.Value == "" {
		return &Payload{OK: false, Message: "没有可复制的内容"}, nil
	}
	if err := winsys.CopyText(request.Value, request.Sensitive); err != nil {
		return a.fail(err)
	}
	if !request.Sensitive {
		return &Payload{OK: true, Message: "已复制"}, nil
	}
	text := request.Value
	time.AfterFunc(secretClipboardTTL, func() { winsys.ClearClipboardIfEqual(text) })
	return &Payload{OK: true, Message: "已复制，45 秒后自动清除"}, nil
}

// Only an explicit local UI action gets one unmasked value.
func (a *App) revealVariable(raw string) (*Payload, error) {
	var request struct {
		ID        string `json:"id"`
		SystemKey string `json:"systemKey"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	if request.SystemKey != "" && request.ID == "" {
		entries, err := a.env.List()
		if err != nil {
			return a.fail(err)
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name, request.SystemKey) {
				return &Payload{OK: true, Value: entry.Expanded}, nil
			}
		}
		return &Payload{OK: false, Message: "系统变量不存在"}, nil
	}
	if request.ID == "" || request.SystemKey != "" {
		return &Payload{OK: false, Message: "请选择一条变量"}, nil
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	payload, err := a.store.Load()
	if err != nil {
		return a.fail(err)
	}
	for _, profile := range payload.Profiles {
		for _, variable := range profile.Variables {
			if variable.ID == request.ID {
				return &Payload{OK: true, Value: variable.Value}, nil
			}
		}
	}
	return &Payload{OK: false, Message: "变量不存在或已被删除"}, nil
}

func (a *App) updateCheck(ctx context.Context) (*Payload, error) {
	if !winsys.IsInstalled() {
		return &Payload{OK: false, Message: "开发态不参与更新：请使用安装后的 EnvBox"}, nil
	}
	service := update.NewService()
	available, err := service.Check(ctx)
	if err != nil {
		// "已是最新" and "已跳过" are normal answers, not failures.
		if update.IsNoOp(err) {
			return &Payload{OK: true, Message: userMessage(err)}, nil
		}
		return &Payload{OK: false, Message: userMessage(err)}, nil
	}
	state, stateErr := a.State()
	if stateErr != nil {
		return a.fail(stateErr)
	}
	state.Update.Available = available.Version
	state.Update.Notes = available.Notes
	return &Payload{OK: true, Message: "发现新版本 " + available.Version, State: state}, nil
}

func (a *App) updateDownload(ctx context.Context) (*Payload, error) {
	if !winsys.IsInstalled() {
		return &Payload{OK: false, Message: "开发态不参与更新：请使用安装后的 EnvBox"}, nil
	}
	service := update.NewService()
	available, err := service.Check(ctx)
	if err != nil {
		return a.fail(err)
	}
	pending, err := service.Download(ctx, available)
	if err != nil {
		return a.fail(err)
	}
	state, stateErr := a.State()
	if stateErr != nil {
		return a.fail(stateErr)
	}
	state.Update.Pending = pending.To
	state.Update.CanInstall = true
	return &Payload{OK: true, Message: "安装包已下载并校验通过", State: state}, nil
}

func (a *App) updateInstall() (*Payload, error) {
	if !winsys.IsInstalled() {
		return &Payload{OK: false, Message: "开发态不参与更新：请使用安装后的 EnvBox"}, nil
	}
	pending, err := update.ReadPending()
	if err != nil {
		return a.fail(err)
	}
	if pending == nil {
		return &Payload{OK: false, Message: "没有待安装的更新"}, nil
	}
	if err := update.NewService().Install(pending); err != nil {
		return a.fail(err)
	}
	// The installer replaces the running executable, so the window must close.
	go func() {
		time.Sleep(300 * time.Millisecond)
		if a.notify != nil {
			a.notify("quit")
		}
	}()
	return &Payload{OK: true, Message: "安装程序已启动，EnvBox 即将退出"}, nil
}

func (a *App) exportProfiles(raw string) (*Payload, error) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	var request struct {
		Passphrase string   `json:"passphrase"`
		IDs        []string `json:"ids"`
	}
	if err := decode(raw, &request); err != nil {
		return a.fail(err)
	}
	payload, err := a.store.Load()
	if err != nil {
		return a.fail(err)
	}
	selected := make([]model.EnvProfile, 0, len(payload.Profiles))
	wanted := make(map[string]struct{}, len(request.IDs))
	for _, id := range request.IDs {
		wanted[id] = struct{}{}
	}
	for _, profile := range payload.Profiles {
		if len(wanted) == 0 {
			selected = append(selected, profile)
			continue
		}
		if _, ok := wanted[profile.ID]; ok {
			selected = append(selected, profile)
		}
	}
	if len(selected) == 0 {
		return &Payload{OK: false, Message: "没有可导出的配置"}, nil
	}
	dir, err := winsys.EnsureConfigDir()
	if err != nil {
		return a.fail(err)
	}
	target, err := portable.ExportToFile(dir, selected, request.Passphrase, 0, model.Now())
	if err != nil {
		return a.fail(err)
	}
	return &Payload{OK: true, Message: "已导出：" + target}, nil
}

func systemVariables(entries []winsys.EnvEntry, payload *model.VaultPayload) []SystemVariable {
	applied := make(map[string]struct{}, len(payload.AppliedKeys))
	for _, key := range payload.AppliedKeys {
		applied[strings.ToUpper(key)] = struct{}{}
	}
	// A key that any profile marks secret is concealed here as well. The name is
	// only one kind of evidence: "fees" gives nothing away, the profile it was
	// saved from does, and the value on this machine is the same secret.
	marked := make(map[string]struct{})
	for _, profile := range payload.Profiles {
		for _, variable := range profile.Variables {
			if variable.IsSecret {
				marked[strings.ToUpper(variable.TrimmedKey())] = struct{}{}
			}
		}
	}
	out := make([]SystemVariable, 0, len(entries))
	for _, entry := range entries {
		if entry.Value == "" && entry.Expanded == "" {
			continue
		}
		upper := strings.ToUpper(entry.Name)
		_, isApplied := applied[upper]
		_, isMarked := marked[upper]
		sensitive := isSensitive(entry.Name) || isMarked
		value := entry.Expanded
		if sensitive {
			value = maskedValue
		}
		out = append(out, SystemVariable{
			Key:       entry.Name,
			Value:     value,
			Kind:      kindOf(entry.Type),
			Sensitive: sensitive,
			Applied:   isApplied,
		})
	}
	return out
}

func kindOf(valueType uint32) string {
	switch valueType {
	case winsys.RegExpandSZ:
		return "expand"
	case winsys.RegSZ:
		return "string"
	default:
		return "other"
	}
}

func isSensitive(key string) bool {
	upper := strings.ToUpper(key)
	for _, marker := range []string{"PASSWORD", "SECRET", "TOKEN", "APIKEY", "API_KEY", "PRIVATE", "CREDENTIAL", "AUTH"} {
		if strings.Contains(upper, marker) {
			return true
		}
	}
	return false
}

func toProfileView(profile model.EnvProfile, active bool) ProfileView {
	view := ProfileView{
		ID: profile.ID, Name: profile.Name, Note: profile.Note,
		Tint: profile.Tint, Symbol: profile.Symbol, Active: active,
		UpdatedAt: profile.UpdatedAt.ISO8601(),
		Secrets:   profile.SecretCount(), Variables: make([]VarView, 0, len(profile.Variables)),
	}
	for _, variable := range profile.Variables {
		if variable.IsEnabled {
			view.Enabled++
		}
		value := variable.Value
		masked := false
		if variable.IsSecret && value != "" {
			value = maskedValue
			masked = true
		}
		view.Variables = append(view.Variables, VarView{
			ID: variable.ID, Key: variable.Key, Value: value, Masked: masked,
			Enabled: variable.IsEnabled, Secret: variable.IsSecret, Note: variable.Note,
		})
	}
	return view
}

func settingsView(current settings.Settings) SettingsView {
	return SettingsView{
		HideRestartHint: current.HideRestartHint,
		Check:           string(current.Update.Check),
		SkippedVersion:  current.Update.SkippedVersion,
		LastCheckAt:     current.Update.LastCheckAt,
		LastResult:      current.Update.LastResult,
	}
}

func updateView(current string) UpdateView {
	view := UpdateView{
		Current: current,
		Signing: buildinfo.SigningConfigured(),
		HTMLURL: "https://github.com/" + buildinfo.UpdateRepo + "/releases/latest",
	}
	pending, err := update.ReadPending()
	switch {
	case err != nil:
		view.PendingError = apperr.User(err)
	case pending != nil:
		view.Pending = pending.To
		view.CanInstall = true
	}
	return view
}

// Resolve from the running GUI so custom installation directories work too.
func installedPath(parts ...string) string {
	exe, err := winsys.ExecutablePath()
	if err != nil {
		return ""
	}
	return filepath.Join(append([]string{filepath.Dir(exe)}, parts...)...)
}

func decode(raw string, target any) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("缺少参数")
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("参数格式错误：%w", err)
	}
	return nil
}

func choose(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func newID() string {
	id, err := vault.NewKeyID()
	if err != nil {
		return fmt.Sprintf("id-%d", time.Now().UnixNano())
	}
	return id
}
