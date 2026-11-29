// Demo backend used by index.html?demo=1.
// It mirrors the Go/Swift state contract so the same frontend can be previewed
// in a plain browser without either backend running.

function nowISO() { return new Date().toISOString(); }

const MASK = "••••••••";

function makeVariable(id, key, value, options) {
  const extra = options || {};
  return {
    id: id,
    key: key,
    value: value,
    enabled: extra.enabled !== false,
    secret: Boolean(extra.secret),
    masked: Boolean(extra.secret),
    note: extra.note || ""
  };
}

// The demo host pretends to be an installed build.
const DEMO_HELPER = "C:\\Users\\dev\\AppData\\Local\\Programs\\EnvBox\\bin\\envbox.exe";

function demoState() {
  return {
    version: "1.4.0",
    channel: "stable",
    installed: true,
    activeId: "p1",
    appliedKeys: ["API_BASE_URL", "FEATURE_FLAGS", "HTTP_PROXY", "LOG_LEVEL", "NODE_ENV"],
    profiles: [
      {
        id: "p1",
        name: "本地开发",
        note: "本地 API、调试日志与开发数据库",
        tint: "aurora",
        symbol: "shippingbox.fill",
        active: true,
        updatedAt: new Date(Date.now() - 7 * 60 * 1000).toISOString(),
        variables: [
          makeVariable("v1", "API_BASE_URL", "https://api.staging.envbox.dev/v2"),
          makeVariable("v2", "DATABASE_URL", "postgres://envbox:devpass@127.0.0.1:5432/envbox", { secret: true, note: "本地 Docker" }),
          makeVariable("v3", "FEATURE_FLAGS", "new-editor,fast-sync,command-palette"),
          makeVariable("v4", "HTTP_PROXY", "http://127.0.0.1:6152"),
          makeVariable("v5", "LEGACY_MODE", "1", { enabled: false, note: "仅旧项目使用" }),
          makeVariable("v6", "LOG_LEVEL", "debug"),
          makeVariable("v7", "NODE_ENV", "development"),
          makeVariable("v8", "REDIS_URL", "redis://127.0.0.1:6379/0", { secret: true }),
          makeVariable("v9", "SENTRY_DSN", "https://8f2c1a@o0.ingest.sentry.io/4501", { secret: true })
        ]
      },
      {
        id: "p2",
        name: "预发布",
        note: "staging 集群与灰度开关",
        tint: "ocean",
        symbol: "cloud.fill",
        active: false,
        updatedAt: new Date(Date.now() - 3 * 3600 * 1000).toISOString(),
        variables: [
          makeVariable("w1", "API_BASE_URL", "https://api.staging.envbox.dev/v2"),
          makeVariable("w2", "FLAGS_ENDPOINT", "https://flags.staging.envbox.dev"),
          makeVariable("w3", "LOG_LEVEL", "info"),
          makeVariable("w4", "SENTRY_ENV", "staging"),
          makeVariable("w5", "DATABASE_URL", "postgres://envbox@db.staging.internal:5432/envbox", { secret: true })
        ]
      },
      {
        id: "p3",
        name: "生产排障",
        note: "只读诊断用，勿写入业务流量",
        tint: "ember",
        symbol: "flame.fill",
        active: false,
        updatedAt: new Date(Date.now() - 26 * 3600 * 1000).toISOString(),
        variables: [
          makeVariable("x1", "API_BASE_URL", "https://api.envbox.dev"),
          makeVariable("x2", "LOG_LEVEL", "warn"),
          makeVariable("x3", "NODE_ENV", "production"),
          makeVariable("x4", "HTTP_PROXY", ""),
          makeVariable("x5", "SENTRY_DSN", "https://c91b2f@o0.ingest.sentry.io/4502", { secret: true })
        ]
      }
    ],
    system: [
      { key: "API_BASE_URL", value: "https://api.staging.envbox.dev/v2", kind: "string", sensitive: false, applied: true },
      { key: "DATABASE_URL", value: "postgres://envbox:devpass@127.0.0.1:5432/envbox", kind: "string", sensitive: true, applied: false },
      { key: "EDITOR", value: "code --wait", kind: "string", sensitive: false, applied: false },
      { key: "FEATURE_FLAGS", value: "new-editor,fast-sync,command-palette", kind: "string", sensitive: false, applied: true },
      { key: "GOPATH", value: "C:\\Users\\dev\\go", kind: "path", sensitive: false, applied: false },
      { key: "HOME", value: "C:\\Users\\dev", kind: "path", sensitive: false, applied: false },
      { key: "HTTP_PROXY", value: "http://127.0.0.1:6152", kind: "string", sensitive: false, applied: true },
      { key: "JAVA_HOME", value: "C:\\Program Files\\Java\\jdk-21", kind: "path", sensitive: false, applied: false },
      { key: "LANG", value: "zh_CN.UTF-8", kind: "string", sensitive: false, applied: false },
      { key: "LOG_LEVEL", value: "debug", kind: "string", sensitive: false, applied: true },
      { key: "NODE_ENV", value: "development", kind: "string", sensitive: false, applied: true },
      { key: "NODE_OPTIONS", value: "--max-old-space-size=4096", kind: "string", sensitive: false, applied: false },
      { key: "PATH", value: "%USERPROFILE%\\bin;%APPDATA%\\npm;C:\\Program Files\\nodejs", kind: "expand", sensitive: false, applied: false },
      { key: "PNPM_HOME", value: "%LOCALAPPDATA%\\pnpm", kind: "expand", sensitive: false, applied: false },
      { key: "REDIS_URL", value: "redis://127.0.0.1:6379/0", kind: "string", sensitive: true, applied: false },
      { key: "SHELL", value: "C:\\Program Files\\PowerShell\\7\\pwsh.exe", kind: "path", sensitive: false, applied: false },
      { key: "SSH_AUTH_SOCK", value: "\\\\.\\pipe\\openssh-ssh-agent", kind: "string", sensitive: false, applied: false },
      { key: "TERM", value: "xterm-256color", kind: "string", sensitive: false, applied: false }
    ],
    settings: { check: "daily", skippedVersion: "", lastCheckAt: "2026-11-05T07:30:00Z", lastResult: "up-to-date" },
    update: { current: "1.4.0", available: "", signing: true, canInstall: false, notes: "", pending: "", htmlUrl: "https://github.com/Ohhu/EnvBox/releases" },
    shell: { installed: true, profilePath: "%USERPROFILE%\\Documents\\PowerShell\\Microsoft.PowerShell_profile.ps1" },
    autostart: { enabled: true },
    cliPath: DEMO_HELPER,
    skillPath: "C:\\Users\\dev\\AppData\\Local\\Programs\\EnvBox\\skills\\envbox\\SKILL.md",
    warning: ""
  };
}

// uniqueName mirrors the host: append " 2", " 3"… until the name is free.
function uniqueName(proposed, profiles) {
  const base = String(proposed || "").trim() || "未命名配置";
  const taken = new Set(profiles.map(function (p) { return p.name.trim().toLowerCase(); }));
  if (!taken.has(base.toLowerCase())) return base;
  for (let index = 2; ; index += 1) {
    const candidate = base + " " + index;
    if (!taken.has(candidate.toLowerCase())) return candidate;
  }
}

export class DemoBackend {
  constructor() {
    this.data = demoState();
    this.nextVariableID = 1;
    this.kind = "demo";
    this.agentSetup = {ready:true, targets:[["claude", "Claude Code", ".claude"], ["codex", "Codex", ".agents"], ["cursor", "Cursor", ".cursor"]].map(([id,label,dir]) => ({id,label,status:"absent",destination:["C:","Users","dev",dir,"skills","envbox"].join("\\")}))};
  }

  async state() {
    const state = structuredClone(this.data);
    for (const p of state.profiles) for (const v of p.variables) if (v.secret && v.value) v.value = MASK;
    for (const v of state.system) if (v.sensitive) v.value = MASK;
    return state;
  }

  syncEnvironment(profile) {
    const data = this.data;
    const variables = profile ? profile.variables.filter(v => v.enabled && !v.secret) : [];
    const replaced = new Set([...data.appliedKeys, ...variables.map(v => v.key)].map(k => k.toUpperCase()));
    data.system = data.system.filter(v => !replaced.has(v.key.toUpperCase()));
    data.system.push(...variables.map(v => ({key:v.key, value:v.value, kind:"string", sensitive:false, applied:true})));
    data.system.sort((a,b) => a.key.localeCompare(b.key));
    data.appliedKeys = variables.map(v => v.key);
  }

  async dispatch(action, payload) {
    if (action === "agent-status" || action === "install-agent-skill") {
      if (action === "install-agent-skill") {
        const target = this.agentSetup.targets.find(a => a.id === payload?.agent);
        if (!target) return {ok:false, message:"未知 Agent"};
        target.status = "installed";
      }
      return {ok:true, agentSetup:structuredClone(this.agentSetup), message:action === "agent-status" ? "演示目录，不会写入磁盘。" : "已模拟安装，未写入磁盘。"};
    }
    const data = this.data;
    const profile = payload && payload.id ? data.profiles.find(function (p) { return p.id === payload.id; }) : null;
    let message = "已保存";
    let ok = true;
    let value;
    let focus = "";

    if (action === "apply" && profile) {
      data.profiles.forEach(function (item) { item.active = false; });
      profile.active = true;
      data.activeId = profile.id;
      this.syncEnvironment(profile);
      message = "已应用 " + profile.name + "（" + data.appliedKeys.length + " 个变量）";
    } else if (action === "deactivate") {
      data.profiles.forEach(function (item) { item.active = false; });
      data.activeId = "";
      this.syncEnvironment(null);
      message = "已移除全部变量";
    } else if (action === "save-profile" && payload && payload.profile) {
      const incoming = payload.profile;
      const name = String(incoming.name || "").trim();
      const duplicate = data.profiles.some(function (p) {
        return p.id !== incoming.id && p.name.trim().toLowerCase() === name.toLowerCase();
      });
      if (!name) {
        ok = false;
        message = "配置名不能为空";
      } else if (duplicate) {
        ok = false;
        message = "配置名重复：" + name;
      } else {
        const index = data.profiles.findIndex(function (p) { return p.id === incoming.id; });
        const copy = structuredClone(incoming);
        // A masked value coming back means "unchanged", the same rule both hosts use.
        copy.variables = copy.variables.map(variable => {
          if (!variable.id) variable.id = "demo-v" + this.nextVariableID++;
          if (variable.value !== MASK || index < 0) return variable;
          const previous = data.profiles[index].variables.find(function (item) { return item.id === variable.id; });
          if (previous) variable.value = previous.value;
          return variable;
        });
        copy.name = name;
        copy.updatedAt = nowISO();
        if (index >= 0) {
          copy.active = data.profiles[index].active;
          data.profiles[index] = copy;
        } else {
          copy.id = "p" + Date.now().toString(36);
          copy.active = false;
          data.profiles.push(copy);
        }
        if (copy.active) this.syncEnvironment(copy);
        message = "配置已保存";
      }
    } else if (action === "reveal" && payload) {
      let found = payload.systemKey ? data.system.find(function (item) { return item.key === payload.systemKey; }) : null;
      data.profiles.forEach(function (p) {
        p.variables.forEach(function (v) { if (v.id === payload.id) found = v; });
      });
      if (found) {
        value = found.value;
        message = "";
      } else {
        ok = false;
        message = "变量不存在或已被删除";
      }
    } else if (action === "delete-profile" && payload) {
      data.profiles = data.profiles.filter(function (p) { return p.id !== payload.id; });
      if (data.activeId === payload.id) { data.activeId = ""; this.syncEnvironment(null); }
      message = "配置已删除";
    } else if (action === "save-settings" && payload) {
      if (payload.check) data.settings.check = payload.check;
      if (typeof payload.hideRestartHint === "boolean") data.settings.hideRestartHint = payload.hideRestartHint;
      message = "设置已保存";
    } else if (action === "set-autostart" && payload) {
      data.autostart.enabled = Boolean(payload.enabled);
      message = payload.enabled ? "已开启开机启动" : "已关闭开机启动";
    } else if (action === "shell-install") {
      data.shell.installed = true;
      message = "Shell 集成已安装";
    } else if (action === "shell-uninstall") {
      data.shell.installed = false;
      message = "Shell 集成已移除";
    } else if (action === "update-check") {
      data.settings.lastCheckAt = nowISO();
      data.settings.lastResult = "up-to-date";
      message = "已是最新版本";
    } else if (action === "update-download") {
      message = "演示模式下不下载安装包";
      ok = false;
    } else if (action === "update-install") {
      message = "演示模式下不执行安装";
      ok = false;
    } else if (action === "duplicate-profile" && profile) {
      const source = data.profiles.find(function (p) { return p.id === payload.id; });
      if (!source) {
        ok = false;
        message = "找不到要复制的配置";
      } else {
        const copy = structuredClone(source);
        copy.id = "p" + Date.now().toString(36);
        copy.name = uniqueName(source.name + " 副本", data.profiles);
        copy.active = false;
        copy.updatedAt = nowISO();
        copy.variables.forEach(function (v, i) { v.id = copy.id + "v" + i; });
        data.profiles.push(copy);
        message = "已复制配置：" + copy.name;
        focus = copy.id;
      }
    } else if (action === "import-pick") {
      // Demo: show the password sheet with a plausible file, so the flow can be
      // reviewed without a native dialog. The import itself stays unavailable.
      message = "";
      focus = "";
      return {
        ok: true,
        message: "",
        pick: { name: "envbox-20261109-143000.envbox", bytes: 2048 },
        state: await this.state()
      };
    } else if (action === "import") {
      message = "演示模式下不导入文件";
      ok = false;
    } else if (action === "export") {
      message = "演示模式下不生成导出文件";
      ok = false;
    } else if (action) {
      message = "演示模式不支持：" + action;
      ok = false;
    }

    return { ok: ok, message: message, value: value, focus: focus, state: await this.state() };
  }
}
