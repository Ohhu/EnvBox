# 桌面交互兼容矩阵

两端对齐的是**操作、目标、禁用条件和结果**，不是标题栏像素。发布版 macOS 使用 SwiftUI；Windows 使用 Wails + WebView2。浏览器演示不代表任何原生窗口。新增跨平台操作时，先更新下面的行，再修改对应宿主与测试。

| 交互 | 共同约定 | macOS 原生适配 | Windows 原生适配 |
| --- | --- | --- | --- |
| 顶栏与窗口管理 | 保留系统窗口边界；网页不模拟窗口控制 | 全局应用菜单、统一工具栏、系统红绿灯与全屏 | 系统标题栏、窗口级原生菜单、Alt+Space 系统菜单、缩放及 Win11 贴靠布局（依系统设置） |
| 新建 / 导入 / 导出全部 | 菜单与页面使用相同处理；导入使用文件选择器，导出保留密码确认；空库不导出 | 文件菜单；⌘N / ⌘O / ⇧⌘E。工具栏也可新建 | 文件菜单（Alt+F）；Ctrl+N / Ctrl+O / Ctrl+Shift+E |
| 查找 / 刷新 | 查找聚焦当前列表的搜索框；刷新不切换页面 | 编辑与环境菜单；⌘F / ⌘R | 工具与环境菜单；Ctrl+F / Ctrl+R |
| 应用 / 停用 | 应用针对**当前选中的配置**，不回退到已激活配置；停用针对**已激活**配置。无相应目标时禁用 | 环境菜单、工具栏；⌘Return 应用 | 环境菜单；Ctrl+Enter 应用，停用另行确认 |
| 编辑变量 | 已启用配置在保存后自动同步普通变量；草稿不会切换当前环境。敏感项仅留在加密库 | 配置行可复制名称、编辑或确认删除；系统快照只读 | 同左；复制名称不请求变量明文 |
| 收起敏感值 | 一次收回当前已展开的明文，不用于安装验证 | 环境 → 隐藏所有敏感值 | 环境 → 隐藏所有敏感值 |
| 设置与焦点 | 保留编辑草稿；模态交互期间不能用菜单另开操作 | EnvBox → 设置（⌘,）；独立设置窗口和原生标签；命令只发往有焦点的主窗口 | 工具 → 设置（Ctrl+,）或侧栏齿轮；在当前窗口内导航，原生命令跟随页面模态状态 |
| 关闭与退出 | 关主窗口不等于退出；常驻入口可重新打开 | 菜单栏常驻项；应用菜单退出 | 关闭或 Alt+F4 隐藏到通知区域；托盘菜单退出 |
| Agent 接入 | 用户选择客户端，先看目标与状态，然后显式安装；其他 Agent 复制本地安装提示词 | 设置 → Agent 接入；系统分段选择与剪贴板，CLI 从当前 app bundle 定位 | 设置 → CLI 与 Skill；选择框与原生剪贴板，CLI 相对当前 GUI 可执行文件定位 |
| 环境集成 | 只发布非敏感项；技能接入不启用 Shell 集成 | launchd、登录钥匙串；可选 Zsh | HKCU、DPAPI；可选 PowerShell |

## Agent 目录与边界

| Agent | 用户级默认目录（相对主目录） | 接入方式 |
| --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/skills) | `.claude/skills/envbox` | 添加内置技能 |
| [Codex](https://developers.openai.com/codex/skills/) | `.agents/skills/envbox` | 添加到用户级共享 skills 目录；同样搜索此目录的客户端也可能发现它 |
| [Cursor](https://cursor.com/docs/skills) | `.cursor/skills/envbox` | 添加到 Cursor 用户级目录 |
| 其他 / 自定义目录 / WSL 或远程 Agent | 不猜测，不跨用户或主机写入 | 复制提示词，由该 Agent 核对其官方机制；不支持则停止 |

只从当前安装读取内置 `SKILL.md`，原样复制，并配套一份 UTF-8 的 `CLI_PATH.txt`（实际可执行文件的完整路径、末尾换行）。不下载、不改 PATH、项目、Agent 配置、Shell 或配置库。目标相同则无需写入；已有不同文件、残缺目录或重定向则保留原样。更换应用位置或升级后出现冲突时，先自行备份并核对旧目录，再刷新；不会静默升级用户技能。安装状态只说明本地文件是否匹配，并不表示 Agent 已运行或已加载。新开会话或按客户端要求重新加载。

## 实现与验收

- macOS：[命令及可用性](../Sources/EnvBoxUI/MainWindowCommand.swift)、[原生菜单](../Sources/EnvBoxUI/EnvBoxScene.swift)、[接入界面](../Sources/EnvBoxUI/Views/AgentAccessView.swift)、[安装器](../Sources/EnvBoxCore/Services/AgentSkillInstaller.swift)。不要只改实验性的 WebKit 壳。
- Windows：[窗口菜单](../cmd/windows/envbox/menu_windows.go)注册加速键，向页面投递白名单动作；[菜单条件](../shared/ui/assets/menu-commands.js)同步可用性；[设置](../shared/ui/assets/agent-settings.js)只提交客户端 ID。[服务](../cmd/windows/envbox/service.go)独立处理 `agent-status` / `install-agent-skill`，不经 vault 或 Shell。[安装器](../internal/core/agentskill/install.go)掌管实际路径。
- 回归：`swift test`、Windows 上 `go test ./...` 与 `go vet ./...`、`node --test Tests/Web/commands.test.mjs`。覆盖空库、非激活选中配置、密码弹窗、重复安装、冲突及不可用状态。测试使用临时主目录；演示页绝不写真实技能目录。
- 真机验收：键盘打开原生菜单；在编辑中按新建/应用，不得丢失输入；检查关闭后从常驻入口恢复。macOS 检查原生标签、焦点与红绿灯；Windows 11 检查 Alt 助记键、贴靠、125%/150% 缩放和高对比度。浏览器预览只验证内容和命令路由，不代替这一步。
