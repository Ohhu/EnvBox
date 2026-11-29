//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ohhu/EnvBox/internal/core/model"
	"github.com/Ohhu/EnvBox/internal/windows/shell"
	"github.com/Ohhu/EnvBox/internal/windows/vault"
	"github.com/Ohhu/EnvBox/internal/windows/winsys"
	"golang.org/x/sys/windows/registry"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(winsys.ConfigDirEnv, dir)
	t.Setenv("ENVBOX_SKIP_BROADCAST", "1")
	store := &vault.Store{Path: filepath.Join(dir, "vault.envbox"), Provider: &vault.MemoryProvider{ID: "k"}}
	payload := model.EmptyVaultPayload(model.Now())
	payload.Profiles = []model.EnvProfile{{
		ID: "p1", Name: "工作",
		Variables: []model.EnvVariable{
			{ID: "v1", Key: "API_TOKEN", Value: "real-secret", IsEnabled: true, IsSecret: true},
			{ID: "v2", Key: "REGION", Value: "cn", IsEnabled: true},
		},
	}}
	if err := store.Save(payload); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return &App{
		store: store,
		env:   &fakeEnv{},
		shell: &shell.Integration{Dir: dir, ProfilePath: filepath.Join(dir, "profile.ps1")},
	}
}

func TestSaveProfileKeepsMaskedSecret(t *testing.T) {
	app := newTestApp(t)
	state, err := app.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if len(state.Profiles) != 1 {
		t.Fatalf("unexpected profiles %+v", state.Profiles)
	}

	// This is exactly what the editor posts back: the list view object with the
	// secret replaced by bullets.
	view := state.Profiles[0]
	view.Name = "工作（改名）"
	if _, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view})); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	payload, err := app.store.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	stored := payload.Profiles[0]
	if stored.Name != "工作（改名）" {
		t.Fatalf("name not saved: %q", stored.Name)
	}
	for _, variable := range stored.Variables {
		if variable.Key == "API_TOKEN" && variable.Value != "real-secret" {
			t.Fatalf("secret was overwritten with %q", variable.Value)
		}
	}
}

func TestSaveProfileAcceptsNewSecretValue(t *testing.T) {
	app := newTestApp(t)
	state, err := app.State()
	if err != nil {
		t.Fatal(err)
	}
	view := state.Profiles[0]
	for i := range view.Variables {
		if view.Variables[i].Key == "API_TOKEN" {
			view.Variables[i].Value = "rotated-secret"
		}
	}
	if _, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view})); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, variable := range payload.Profiles[0].Variables {
		if variable.Key == "API_TOKEN" && variable.Value != "rotated-secret" {
			t.Fatalf("new value not stored: %q", variable.Value)
		}
	}
}

func TestSaveProfileRestoresMaskedValueAfterUnflagging(t *testing.T) {
	app := newTestApp(t)
	state, err := app.State()
	if err != nil {
		t.Fatal(err)
	}
	view := state.Profiles[0]
	for i := range view.Variables {
		if view.Variables[i].Key == "API_TOKEN" {
			view.Variables[i].Secret = false // user cleared the secret checkbox
		}
	}
	if _, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view})); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, variable := range payload.Profiles[0].Variables {
		if variable.Key == "API_TOKEN" && variable.Value != "real-secret" {
			t.Fatalf("取消 secret 勾选后原值被 %q 覆盖", variable.Value)
		}
	}
}

func TestSaveProfileRejectsUnknownMaskedValue(t *testing.T) {
	app := newTestApp(t)
	state, err := app.State()
	if err != nil {
		t.Fatal(err)
	}
	view := state.Profiles[0]
	for i := range view.Variables {
		if view.Variables[i].Key == "API_TOKEN" {
			view.Variables[i].ID = "rotated-id" // no stored original to inherit
		}
	}
	payload, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if payload.OK {
		t.Fatal("应当拒绝把掩码写回库")
	}
	stored, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, variable := range stored.Profiles[0].Variables {
		if variable.Value == maskedValue {
			t.Fatal("掩码被写入配置库")
		}
	}
}

func TestSaveProfileCreatesNewProfile(t *testing.T) {
	app := newTestApp(t)
	created, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": map[string]any{
		"id": "", "name": "新配置", "note": "",
		"variables": []map[string]any{{"id": "", "key": "NEW_KEY", "value": "v", "enabled": true, "secret": false}},
	}}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !created.OK {
		t.Fatalf("新建失败：%s", created.Message)
	}
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Profiles) != 2 {
		t.Fatalf("期望 2 个配置，实际 %d", len(payload.Profiles))
	}
	var found bool
	for _, profile := range payload.Profiles {
		if profile.Name == "新配置" {
			found = true
			if profile.ID == "" {
				t.Fatal("新配置没有拿到 ID")
			}
			if len(profile.Variables) != 1 || profile.Variables[0].Key != "NEW_KEY" {
				t.Fatalf("变量未保存：%+v", profile.Variables)
			}
		}
	}
	if !found {
		t.Fatal("新配置未写入配置库")
	}
}

func TestSaveProfileTrimsNameAndNote(t *testing.T) {
	app := newTestApp(t)
	created, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": map[string]any{
		"id": "", "name": "  预发布  ", "note": "  staging  ", "variables": []any{},
	}}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !created.OK {
		t.Fatalf("新建失败：%s", created.Message)
	}
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range payload.Profiles {
		if profile.Name == "预发布" {
			if profile.Note != "staging" {
				t.Fatalf("备注没有去掉空白：%q", profile.Note)
			}
			return
		}
	}
	t.Fatalf("没有找到去掉空白后保存的配置：%+v", payload.Profiles)
}

// fakeEnv records what would be written to HKCU so tests do not need registry
// access.
type fakeEnv struct {
	removed []string
	entries []winsys.EnvEntry
}

type recordingEnv struct {
	fakeEnv
	writes   []model.EnvProfile
	previous []string
	fail     error
}

func (e *recordingEnv) Apply(p model.EnvProfile, previous []string) (winsys.ApplyReport, error) {
	e.writes = append(e.writes, p)
	e.previous = slices.Clone(previous)
	if e.fail != nil {
		return winsys.ApplyReport{}, e.fail
	}
	var keys []string
	for _, v := range p.Variables {
		keys = append(keys, v.Key)
	}
	return winsys.ApplyReport{Applied: keys}, nil
}

func TestEditsSyncOnlyTheActivePublicEnvironment(t *testing.T) {
	app := newTestApp(t)
	env := &recordingEnv{}
	app.env = env
	run := func(action string, data any) *Payload {
		t.Helper()
		r, err := app.Dispatch(action, mustJSON(t, data))
		if err != nil || !r.OK {
			t.Fatalf("%s: %+v, %v", action, r, err)
		}
		return r
	}
	active := run("apply", map[string]string{"id": "p1"}).State.Profiles[0]
	save := func(view ProfileView) *Payload { return run("save-profile", map[string]any{"profile": view}) }
	active.Variables = append(active.Variables, VarView{Key: "FRESH", Value: "one", Enabled: true})
	result := save(active)
	if result.State.ActiveNeedsApply || !slices.Equal(result.State.AppliedKeys, []string{"REGION", "FRESH"}) {
		t.Fatal("added key not applied")
	}
	active = result.State.Profiles[0]
	active.Variables[2].Value = "two"
	active = save(active).State.Profiles[0]
	if got := env.writes[len(env.writes)-1].Variables[1].Value; got != "two" {
		t.Fatal("edit not applied")
	}
	active.Variables[2].Enabled = false
	active = save(active).State.Profiles[0]
	if !slices.Contains(env.previous, "FRESH") {
		t.Fatal("stale key was not passed to writer")
	}
	active.Variables[1].Secret = true
	active = save(active).State.Profiles[0]
	if len(env.writes[len(env.writes)-1].Variables) != 0 {
		t.Fatal("disabled or secret variable was published")
	}
	calls := len(env.writes)
	active.Name = "renamed"
	active.Variables[0].Value = "rotated"
	save(active)
	draft := ProfileView{Name: "draft", Active: true, Variables: []VarView{{Key: "OTHER", Value: "never publish", Enabled: true}}}
	result = save(draft)
	if len(env.writes) != calls || result.State.ActiveID != "p1" {
		t.Fatal("draft, metadata or private-only save changed environment")
	}
}

func TestFailedAutoApplyKeepsDurableEditAndCanRetry(t *testing.T) {
	app := newTestApp(t)
	env := &recordingEnv{}
	app.env = env
	active, err := app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !active.OK {
		t.Fatal(active, err)
	}
	view := active.State.Profiles[0]
	view.Variables = view.Variables[:1] // delete the published REGION, keep a secret in the vault
	env.fail = errors.New("fixture failure")
	r, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view}))
	if err != nil || !r.OK || !r.Warning || !r.State.ActiveNeedsApply {
		t.Fatal("expected saved but pending", r, err)
	}
	stored, err := app.store.Load()
	if err != nil || len(stored.ActiveProfile().Variables) != 1 || !slices.Contains(env.removed, "REGION") {
		t.Fatal("lost edit or cleanup", err)
	}
	env.fail = nil
	r, err = app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !r.OK || r.State.ActiveNeedsApply || len(r.State.AppliedKeys) != 0 {
		t.Fatal("retry did not converge", err, r)
	}
}

func TestStaleEditCannotOverwriteOrPublish(t *testing.T) {
	app := newTestApp(t)
	env := &recordingEnv{}
	app.env = env
	active, err := app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !active.OK {
		t.Fatal(active, err)
	}
	view := active.State.Profiles[0]
	view.UpdatedAt = "outdated-revision"
	view.Variables = nil
	r, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view}))
	if err != nil || r.OK || len(env.writes) != 1 {
		t.Fatal("stale editor published changes", r, err)
	}
	stored, err := app.store.Load()
	if err != nil || len(stored.ActiveProfile().Variables) != 2 {
		t.Fatal("stale editor replaced stored variables", err)
	}
}

type failNthVaultSave struct {
	vault.KeyProvider
	remaining int
}

func (p *failNthVaultSave) LoadOrCreate() (*vault.Key, error) {
	p.remaining--
	if p.remaining == 0 {
		return nil, errors.New("fixture: cannot save publication metadata")
	}
	return p.KeyProvider.LoadOrCreate()
}

func TestUnrecordedAutoApplyThenSecretEditLeavesNoRegistryOrSnapshotLeak(t *testing.T) {
	app := newTestApp(t)
	// A unique disposable Software key, never HKCU\Environment.
	path := `Software\EnvBoxAutoSyncTest-` + newID()
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		key.Close()
		if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	if err := key.SetExpandStringValue("Existing", "%TEMP%"); err != nil {
		t.Fatal(err)
	}
	app.env = &winsys.EnvStore{KeyPath: path}
	active, err := app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !active.OK {
		t.Fatal(active, err)
	}
	view := active.State.Profiles[0]
	view.Variables = append(view.Variables, VarView{Key: "ONLY_IN_ENVBOX", Value: strings.Repeat("a", model.MaxValueBytes), Enabled: true}, VarView{Key: "EXISTING", Value: "overwritten", Enabled: true})
	app.store.Provider = &failNthVaultSave{KeyProvider: app.store.Provider, remaining: 2} // save edit, fail activation commit
	r, err := app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view}))
	if err != nil || !r.OK || !r.Warning || !r.State.ActiveNeedsApply {
		t.Fatal(r, err)
	}
	if _, err := os.Stat(filepath.Join(app.shell.Dir, "active.ps1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("uncommitted snapshot survived", err)
	}
	check := func() {
		t.Helper()
		if _, _, err := key.GetStringValue("ONLY_IN_ENVBOX"); !errors.Is(err, registry.ErrNotExist) {
			t.Fatal("new untracked registry entry survived", err)
		}
		if v, typ, err := key.GetStringValue("Existing"); err != nil || v != "%TEMP%" || typ != registry.EXPAND_SZ {
			t.Fatal("existing registry value or type was not restored", err)
		}
	}
	check()
	view = r.State.Profiles[0]
	for i := range view.Variables {
		if view.Variables[i].Key != "REGION" {
			view.Variables[i].Secret = true
		}
	}
	r, err = app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": view}))
	if err != nil || !r.OK || r.Warning || r.State.ActiveNeedsApply || !slices.Equal(r.State.AppliedKeys, []string{"REGION"}) {
		t.Fatal(r, err)
	}
	check()
}

func TestFailedSwitchReturnsOldOwnerAsPending(t *testing.T) {
	app := newTestApp(t)
	env := &recordingEnv{}
	app.env = env
	result, err := app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !result.OK {
		t.Fatal(result, err)
	}
	draft := ProfileView{Name: "Other", Variables: []VarView{{Key: "REGION", Value: "other", Enabled: true}}}
	result, err = app.Dispatch("save-profile", mustJSON(t, map[string]any{"profile": draft}))
	if err != nil || !result.OK {
		t.Fatal(result, err)
	}
	var id string
	for _, p := range result.State.Profiles {
		if p.Name == draft.Name {
			id = p.ID
		}
	}
	if id == "" {
		t.Fatal("missing draft")
	}
	app.store.Provider = &failNthVaultSave{KeyProvider: app.store.Provider, remaining: 2}
	result, err = app.Dispatch("apply", mustJSON(t, map[string]string{"id": id}))
	if err != nil || result.OK || result.State == nil || result.State.ActiveID != "p1" || !result.State.ActiveNeedsApply {
		t.Fatal("failed switch must expose pending old owner", result, err)
	}
	result, err = app.Dispatch("apply", `{"id":"p1"}`)
	if err != nil || !result.OK || result.State.ActiveNeedsApply || env.writes[len(env.writes)-1].Variables[0].Value != "cn" {
		t.Fatal("explicit retry did not restore old projection", result, err)
	}
}

func TestRestartHintChoicePersistsIndependentlyOfUpdateSettings(t *testing.T) {
	app := newTestApp(t)
	for _, args := range []string{`{"hideRestartHint":true}`, `{"check":"weekly"}`} {
		if r, err := app.Dispatch("save-settings", args); err != nil || !r.OK || !r.State.Settings.HideRestartHint {
			t.Fatal(r, err)
		}
	}
	r, err := app.Dispatch("save-settings", `{"hideRestartHint":false}`)
	if err != nil || !r.OK || r.State.Settings.HideRestartHint || r.State.Settings.Check != "weekly" {
		t.Fatal(r, err)
	}
}

func TestStateMasksSecretsUntilReveal(t *testing.T) {
	app := newTestApp(t)
	state, err := app.State()
	if err != nil {
		t.Fatal(err)
	}
	for _, variable := range state.Profiles[0].Variables {
		if variable.Key == "API_TOKEN" && variable.Value != maskedValue {
			t.Fatalf("列表不该出现明文：%q", variable.Value)
		}
	}

	answer, err := app.Dispatch("reveal", mustJSON(t, map[string]any{"id": "v1"}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !answer.OK || answer.Value != "real-secret" {
		t.Fatalf("明文字段没回来：%+v", answer)
	}

	unknown, err := app.Dispatch("reveal", mustJSON(t, map[string]any{"id": "gone"}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if unknown.OK {
		t.Fatal("未知变量应当报错")
	}
}

func TestCopyRejectsEmptyValue(t *testing.T) {
	app := newTestApp(t)
	answer, err := app.Dispatch("copy", mustJSON(t, map[string]any{"value": "", "sensitive": true}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if answer.OK {
		t.Fatal("空内容不该占用剪贴板")
	}
}

func (f *fakeEnv) List() ([]winsys.EnvEntry, error) { return f.entries, nil }

func (f *fakeEnv) RollbackUntracked(winsys.ApplyReport) error { return nil }

func (f *fakeEnv) Apply(model.EnvProfile, []string) (winsys.ApplyReport, error) {
	return winsys.ApplyReport{}, nil
}

func (f *fakeEnv) Remove(names []string) ([]string, error) {
	f.removed = append(f.removed, names...)
	return names, nil
}

func TestDeleteActiveProfileClearsMachineState(t *testing.T) {
	app := newTestApp(t)
	env := &fakeEnv{}
	app.env = env
	payload, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	active := "p1"
	payload.ActiveProfileID = &active
	payload.AppliedKeys = []string{"REGION"}
	if err := app.store.Save(payload); err != nil {
		t.Fatal(err)
	}

	result, err := app.Dispatch("delete-profile", mustJSON(t, map[string]any{"id": "p1"}))
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if !result.OK {
		t.Fatalf("删除失败：%s", result.Message)
	}

	after, err := app.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if after.ActiveProfileID != nil {
		t.Fatal("删除生效配置后仍标记为激活")
	}
	if len(after.AppliedKeys) != 0 {
		t.Fatalf("删除后仍记录已写入变量：%v", after.AppliedKeys)
	}
	if len(after.Profiles) != 0 {
		t.Fatalf("配置没有被删除：%+v", after.Profiles)
	}
	if len(env.removed) != 1 || env.removed[0] != "REGION" {
		t.Fatalf("没有把已写入的变量从系统中移除：%v", env.removed)
	}
}

// systemVariables is pure: it turns registry entries into the UI list, so the
// mapping is testable without registry access.
func TestSystemVariablesFromEntries(t *testing.T) {
	// A legacy environment may still contain a value already marked private.
	payload := &model.VaultPayload{AppliedKeys: []string{"demo_token"}}
	entries := []winsys.EnvEntry{
		{Name: "DEMO_TOKEN", Value: "plain", Expanded: "plain", Type: winsys.RegSZ},
		{Name: "DEMO_REGION", Value: "%USERPROFILE%\\x", Expanded: "C:\\Users\\x", Type: winsys.RegExpandSZ},
		{Name: "EMPTY_BOTH", Value: "", Expanded: ""},
	}
	vars := systemVariables(entries, payload)
	if len(vars) != 2 {
		t.Fatalf("空值应被跳过，得到 %d 条：%+v", len(vars), vars)
	}
	if vars[0].Key != "DEMO_TOKEN" || !vars[0].Applied || vars[0].Kind != "string" {
		t.Fatalf("首条不符合预期：%+v", vars[0])
	}
	if vars[1].Value != "C:\\Users\\x" || vars[1].Kind != "expand" || vars[1].Applied {
		t.Fatalf("展开值或来源标记不符合预期：%+v", vars[1])
	}
}

func TestSystemVariablesMarksSensitive(t *testing.T) {
	vars := systemVariables([]winsys.EnvEntry{{Name: "API_TOKEN", Value: "x", Expanded: "x", Type: winsys.RegSZ}}, &model.VaultPayload{})
	if len(vars) != 1 || !vars[0].Sensitive || vars[0].Value != maskedValue {
		t.Fatalf("令牌类变量应标记为敏感：%+v", vars)
	}
}

func TestSystemVariablesHonourProfileSecrets(t *testing.T) {
	app := newTestApp(t)
	payload, err := app.store.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	entries := []winsys.EnvEntry{
		{Name: "fees", Value: "13456789", Expanded: "13456789"},
		{Name: "OA", Value: "bpm_query", Expanded: "bpm_query"},
		{Name: "REGION", Value: "cn", Expanded: "cn"},
		{Name: "API_TOKEN", Value: "s3cret", Expanded: "s3cret"},
	}
	// "fees" and "OA" carry nothing sensitive in their names, but the profile the
	// user saved them from marks them secret; the live value is the same secret.
	payload.Profiles[0].Variables = append(payload.Profiles[0].Variables,
		model.EnvVariable{ID: "v9", Key: "fees", Value: "13456789", IsSecret: true},
		model.EnvVariable{ID: "v10", Key: "OA", Value: "bpm_query", IsSecret: true},
	)

	sensitive := map[string]bool{}
	for _, variable := range systemVariables(entries, payload) {
		sensitive[variable.Key] = variable.Sensitive
	}
	for _, key := range []string{"fees", "OA"} {
		if !sensitive[key] {
			t.Fatalf("%s must be concealed: its profile entry is secret", key)
		}
	}
	if !sensitive["API_TOKEN"] {
		t.Fatal("the name heuristic must keep working")
	}
	if sensitive["REGION"] {
		t.Fatal("REGION contains no secret")
	}
}
