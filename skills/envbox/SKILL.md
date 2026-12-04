---
name: envbox
description: 查找 EnvBox 当前激活配置中的环境变量，或用已保存的变量运行命令、调用 API。用户问“我配过哪些环境变量”“配过这个服务的 API Key 吗”，或要找 token 等敏感环境变量时，用 `envbox describe` 查询，只返回元数据，不显示变量值。
compatibility: 需要安装支持 --secret-stdin 的 EnvBox（Windows 或 macOS）。
---

从本技能目录的 `CLI_PATH.txt` 读取 CLI 绝对路径。确认它指向用户认可的 EnvBox 安装位置后，按路径直接调用，不拼接命令或使用 `eval`。文件缺失、路径失效或不可信时，从 EnvBox 设置的「Agent 接入」或「CLI 与 Skill」获取，不猜测或下载替代程序。下文的 `envbox` 指这个绝对路径。

**查变量。** 知道键名用 `envbox describe KEY`；只知道服务或用途，用 `envbox describe` 列出已启用的变量，再按返回的 `name` 筛选。只问“有没有”就报告匹配的键名。`available: false` 表示没有激活配置；已激活但无匹配，就报告“当前配置未找到”。不改查系统环境或旧快照。

**用普通变量。** 先用 `envbox describe KEY` 确认目标键已启用，再用 `envbox exec -- PROGRAM [ARGS...]` 运行用户指定的可信程序。子进程也可能继承其他环境变量。每次 `exec` 都使用执行时的激活配置，之前的查询不会锁定它。

**用凭据。** 用 `envbox describe KEY` 确认 `isSecret` 为真；未标敏感时，请用户先在 EnvBox 中标记。使用用户认可的接收程序绝对路径和目的地，不明确就先询问。`envbox exec --secret-stdin KEY -- ABSOLUTE_PROGRAM_PATH [ARGS...]` 每次传入一项凭据，按原始 UTF-8 写入 stdin，不补换行。用 `envbox exec --help` 可检查是否支持该选项。

例：用 curl 8.3+ 向用户指定的 HTTPS 地址发送单行 Bearer token，只返回状态码。`cli` 和 `curl_bin` 分别为已确认的 EnvBox 和 curl 绝对路径，`url` 为该地址：

```sh
"$cli" exec --secret-stdin API_TOKEN -- "$curl_bin" -q --variable 'token@-' --expand-header 'Authorization: Bearer {{token}}' --silent --show-error --output /dev/null --write-out '%{http_code}' "$url"
```

PowerShell 将开头的 `"$cli"` 换为 `& $cli`，`$curl_bin` 指向已确认的 curl.exe，`/dev/null` 换为 `NUL`。

接收程序能读到凭据，不要打印、记录或转存它，只返回任务结果。客户端不能从 stdin 接收凭据时，换用支持的客户端；没有合适的就停止并说明原因，不改用明文参数、环境变量或凭据文件。
