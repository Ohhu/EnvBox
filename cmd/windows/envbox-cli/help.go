//go:build windows

package main

import (
	"fmt"
	"strings"
)

type helpTopic struct {
	name, operands, summary, detail string
}

// Order is the order shown in the command list.
var topics = []helpTopic{
	{"profiles", "", "列出配置及变量数量（JSON）。", ""},
	{"describe", "[KEY...]", "查看激活配置的变量元数据（JSON），不显示值。", "不指定 KEY 时列出全部已启用的变量。"},
	{"apply", "[配置名或ID]", "把配置中的普通变量应用到当前用户环境。", "不指定配置时重新应用当前激活的配置；用 envbox profiles 查看 ID。"},
	{"deactivate", "", "移除上次激活写入的变量，停用配置。", ""},
	{"exec", "[--login] [--secret-stdin KEY] -- PROGRAM [ARGS...]", "用激活配置运行程序，返回该程序的退出码。", "--login（-l）重读注册表环境。--secret-stdin 将一个敏感项的原始 UTF-8 值写入子程序的 stdin，不补换行；使用它时必须用 -- 分隔目标程序。"},
	{"shell", "[status|install|uninstall]", "管理 PowerShell 集成（默认 status）。", ""},
	{"shell status", "", "查看 PowerShell 集成状态（JSON）。", ""},
	{"shell install", "", "刷新激活快照并安装 PowerShell 集成。", ""},
	{"shell uninstall", "", "移除 PowerShell 集成和激活快照。", ""},
	{"update", "[check|download|install|pending|settings]", "检查更新、安装更新或查看设置（默认 check）。", ""},
	{"update check", "[--json]", "检查是否有新版本；--json 输出 JSON。", ""},
	{"update download", "", "下载新版本并校验安装包，不启动安装。", ""},
	{"update install", "", "启动已下载并校验的安装包。", "先用 envbox update pending 查看待安装版本。"},
	{"update pending", "", "查看已下载、待安装的更新。", ""},
	{"update settings", "[--check off|daily|weekly] [--skip-version VERSION | --clear-skip]", "不带参数时只读；带参数时修改更新设置。", "VERSION 示例：1.2.3；--clear-skip 取消跳过。"},
	{"import", "<file.envbox> (--password-stdin | --password <密码>)", "导入加密配置，不覆盖已有配置。", "--password-stdin 从 stdin 读 UTF-8 至 EOF，只去掉末尾一个 LF 或 CRLF，保留空格及其他换行。\nPowerShell 7.1+：Read-Host -MaskInput | envbox import .\\team.envbox --password-stdin\n--password 仅供兼容，明文参数可能出现在命令历史或进程列表中。"},
	{"uninstall-cleanup", "", "清除 EnvBox 自启动项、Shell 集成和激活快照。", "供卸载程序使用。"},
	{"version", "", "显示版本和构建信息。", "也可使用 --version 或 -v。"},
	{"help", "[COMMAND [ACTION]]", "查看命令或操作的帮助。", "例如：envbox help update install 或 envbox update install --help。"},
}

func lookupTopic(name string) (helpTopic, bool) {
	for _, topic := range topics {
		if topic.name == name {
			return topic, true
		}
	}
	return helpTopic{}, false
}

func helpText(name string) string {
	var b strings.Builder
	if name == "" {
		b.WriteString("EnvBox (Windows)\n用法：envbox COMMAND [ARGS...]\n\n")
		for _, t := range topics {
			if !strings.Contains(t.name, " ") {
				fmt.Fprintf(&b, "  %-18s %s\n", t.name, t.summary)
			}
		}
		b.WriteString("\n查看参数：envbox help COMMAND [ACTION]，或在命令后加 --help。\n")
	} else {
		t, _ := lookupTopic(name)
		fmt.Fprintf(&b, "用法：envbox %s\n%s\n", strings.TrimSpace(t.name+" "+t.operands), t.summary)
		if t.detail != "" {
			fmt.Fprintln(&b, t.detail)
		}
		for _, sub := range topics {
			if strings.HasPrefix(sub.name, name+" ") {
				fmt.Fprintf(&b, "  %-12s %s\n", strings.TrimPrefix(sub.name, name+" "), sub.summary)
			}
		}
	}
	return b.String()
}
