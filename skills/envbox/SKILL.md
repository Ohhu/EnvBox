---
name: envbox
description: 使用 EnvBox 激活配置中的令牌、密码或 Cookie 运行用户指定的本地命令，而不把值返回到对话或环境变量。用户提到 EnvBox、配置中的敏感项，或要用已保存的凭据调用 API 时使用。
compatibility: 需要安装支持 --secret-stdin 的 EnvBox（Windows 或 macOS）。
---

先读取本技能目录中的 `CLI_PATH.txt`（若存在）。它是本机 EnvBox CLI 的单行绝对路径，不是脚本；请以单一可执行文件路径传参，不要拼接 Shell 命令或使用 eval。仅用 `--version` 验证。文件缺失、路径失效或不是用户认可的安装位置时，从 EnvBox 设置中的 Agent 接入（CLI 与 Skill）取得实际路径，不要猜测或下载替代程序。下文以 `envbox` 代指它，Windows PowerShell 调用形式为 `& $cli --version`。

先确定用户要用的键名、目标程序和目的地；不明确就询问，不要猜测凭据接收方。用 `envbox describe KEY` 确认激活配置里有这个键且 `isSecret` 为真。只有键名和标记，没有值。没有激活配置，或键缺失、未启用、未标敏感时，请用户在 EnvBox 中处理，不要改读系统环境或旧快照。

在一次调用内把值交给可信程序：

```text
envbox exec --secret-stdin KEY -- PROGRAM [ARGS...]
```

stdin 是该项原始 UTF-8 字节，不自动补换行；一次一项。优先使用程序自己的 stdin 选项。例如，已授权的 HTTPS 服务需要单行 Bearer token 时，curl 8.3+ 可以把标准输入读入自己的局部变量。将示例地址换成用户指定的目的地，Windows 用 curl.exe：

```sh
envbox exec --secret-stdin API_TOKEN -- curl -q --variable 'token@-' --expand-header 'Authorization: Bearer {{token}}' --silent --show-error --output /dev/null --write-out '%{http_code}' https://api.example.test/status
```

Windows 将 `/dev/null` 换为 `NUL`。自有脚本也可以在进程内读 stdin，例如 Python 的 `token = sys.stdin.buffer.read().decode("utf-8")`，然后交给同一进程中的 SDK。不把 token 再作为另一个进程的参数或环境变量。

不要先输出、复制或转存凭据，也不要通过 `print`、echo、verbose、trace、环境转储或打印请求头来验证。子程序可以读取并泄露收到的内容；只回传任务所需的结果，不假设工具输出会自动脱敏。只支持环境变量、明文参数或凭据文件的工具不适合此模式，改用支持 stdin 的客户端，或先说明限制。
