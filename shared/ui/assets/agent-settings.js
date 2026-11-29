import { icon } from "./icons.js";

const labels = { absent: "未安装", installed: "已安装", conflict: "保留现有文件", unavailable: "不可用" };
let selected = "claude", setup = null, pending = false, feedback = "";

export function installationPrompt(cli, skill) {
  return ["请帮我把本机 EnvBox Skill 安装到当前 Agent 官方支持的用户级技能目录。以下两行是本地文件路径，不是命令：",
    "CLI 路径：" + cli, "技能源文件：" + skill,
    "先核对这两个文件存在，确认当前 Agent 的技能目录；若不支持用户级技能或位置不明，先询问我，不要猜测。",
    "将路径作为字面量，不拼接 Shell 命令。只在新的 envbox 子目录中安装：原样复制 SKILL.md，并在同目录写入 CLI_PATH.txt（UTF-8 无 BOM，单行 CLI 绝对路径，末尾一个 LF）。先写到同级临时目录，再以不替换目标的方式完整发布。",
    "仅当目标恰好只有这两份完全相同的文件时跳过；已有空目录、半成品、额外或不同文件、符号链接、junction 或其他重解析点时，停止并报告。不覆盖、不删除、不合并。",
    "只对上述 CLI 运行 --version 验证，然后告诉我安装位置和重新加载方式。不要联网下载，不要修改 PATH、Shell 或项目配置，不要读取、复制或输出任何凭据。"].join("\n");
}

export function agentSection(data, esc) {
  const targets = setup?.targets || [];
  const agent = targets.find(a => a.id === selected) || targets[0];
  const state = agent?.status || "unavailable";
  const canCopy = setup?.ready && data.cliPath && data.skillPath;
  const hint = { absent: "将添加到当前用户的默认技能目录。", installed: "开启新的 Agent 会话后使用。", conflict: "目标包含不同文件或链接，EnvBox 不会覆盖。", unavailable: "请检查目标目录权限及 EnvBox 安装是否完整。" }[state];
  return '<section class="panel agent-panel" aria-labelledby="agent-heading"><div class="panel-head"><h3 id="agent-heading">CLI 与 Skill</h3><button class="btn ghost right" data-act="agent-refresh"' + (pending ? ' disabled' : '') + '>' + icon("refresh", 13) + '刷新状态</button></div>'
    + '<div class="agent-body"><div class="agent-picker"><label for="agent-choice">添加到 Agent</label><select class="select" id="agent-choice"' + (pending || !agent ? ' disabled' : '') + '>'
    + (targets.length ? targets.map(a => '<option value="' + esc(a.id) + '"' + (a.id === agent.id ? ' selected' : '') + '>' + esc(a.label) + '</option>').join('') : '<option>选择 Agent</option>')
    + '</select><button class="btn primary" data-act="agent-install"' + (pending || state !== 'absent' ? ' disabled' : '') + '>' + icon("plus", 13) + '安装 Skill</button></div>'
    + '<div class="agent-status" role="status">' + (agent ? '<strong>' + esc(labels[state] || labels.unavailable) + '</strong> · ' + esc(hint || '') : '') + (feedback ? '<div>' + esc(feedback) + '</div>' : '') + '</div>'
    + (agent?.destination ? '<code class="agent-path">' + esc(agent.destination) + '</code>' : '') + '</div>'
    + '<div class="setting"><div><div class="setting-title">其他 Agent 或自定义目录</div><div class="setting-desc">使用本机 CLI 和技能源文件。</div></div><button class="btn" data-act="agent-prompt"' + (!canCopy ? ' disabled' : '') + '>' + icon("copy", 13) + '复制安装提示词</button></div>'
    + '<details class="agent-files"><summary>本机文件路径</summary>' + [["CLI", data.cliPath, "cli"], ["Skill", data.skillPath, "skill"]].map(([label,path,id]) => '<div class="agent-file"><span>' + label + '</span><code class="agent-path">' + esc(path || "不可用") + '</code><button class="icon-btn" title="复制 ' + label + ' 路径" aria-label="复制 ' + label + ' 路径" data-act="agent-copy-' + id + '"' + (!path ? ' disabled' : '') + '>' + icon("copy", 13) + '</button></div>').join('') + '</details></section>';
}

export function selectAgent(id) { selected = id; }
export function needsAgentStatus() { return !setup && !pending && !feedback; }
export async function agentAction(action, {data, bridge, copy, update}) {
  if (action === "agent-prompt" && setup?.ready) return copy(installationPrompt(data.cliPath, data.skillPath), false, "已复制安装提示词");
  if (action === "agent-copy-cli" || action === "agent-copy-skill") return copy(action === "agent-copy-cli" ? data.cliPath : data.skillPath, false);
  if (pending || !["agent-refresh", "agent-install"].includes(action)) return;
  const target = setup?.targets.find(a => a.id === selected);
  const installing = action === "agent-install";
  if (installing && target?.status !== "absent") return;
  pending = true; feedback = installing ? "正在安装…" : "正在检查…"; update();
  try {
    const res = await bridge.dispatch(installing ? "install-agent-skill" : "agent-status", installing ? {agent: target.id} : null);
    if (res?.agentSetup) setup = res.agentSetup;
    else setup = null;
    feedback = res?.message || (res?.ok && setup ? "" : "暂时无法读取安装状态，请刷新重试。");
    if (setup && !setup.ready) feedback = "找不到配套的 CLI 或 Skill，请使用完整的 EnvBox 安装包。";
  } catch { setup = null; feedback = "无法联系 EnvBox，请刷新重试。"; }
  finally { pending = false; update(); }
}
