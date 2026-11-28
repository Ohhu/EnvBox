import Foundation

public struct CLIUsageError: LocalizedError {
    public let errorDescription: String?
    init(_ message: String) { self.errorDescription = message }
}

public enum CLITopic: String, CaseIterable {
    case describe, exec, version, help

    public var usage: String {
        switch self {
        case .describe: return "envbox describe [KEY...]"
        case .exec: return "envbox exec [--secret-stdin KEY] [--required-key KEY] [--timeout 秒] -- PROGRAM [ARGS...]"
        case .version: return "envbox version"
        case .help: return "envbox help [命令]"
        }
    }

    public var detail: String {
        switch self {
        case .describe: return "以 JSON 列出激活配置中已启用变量的元数据，不返回变量值。"
        case .exec: return "默认沿用标准输入；--secret-stdin 改用一个已启用的敏感值，不追加换行。\n--required-key 可重复。超时范围 0.5–600 秒，默认 60 秒；超时退出码 124，否则沿用程序退出码。"
        case .version: return "显示 EnvBox 版本。"
        case .help: return "查看指定命令的用法。"
        }
    }

    public static var overview: String {
        "用法：\n" + allCases.map { "  " + $0.usage }.joined(separator: "\n")
    }
}

public enum CLICommand {
    case help(CLITopic?), version, describe([String]), exec(ExecRequest)

    public init(_ args: [String]) throws {
        guard let first = args.first else { throw CLIUsageError(CLITopic.overview) }
        let tail = Array(args.dropFirst())
        let topic: CLITopic
        switch first {
        case "-h", "--help": topic = .help
        case "-v", "--version": topic = .version
        case "mcp", "reveal-policy": throw CLIUsageError("MCP 已移除。请使用 envbox help exec 查看替代用法。")
        default:
            guard let known = CLITopic(rawValue: first) else { throw CLIUsageError("未知命令：\(first)\n" + CLITopic.overview) }
            topic = known
        }
        if tail == ["--help"] || tail == ["-h"] { self = .help(topic); return }
        switch topic {
        case .help:
            if tail.isEmpty { self = .help(nil); return }
            guard tail.count == 1, let target = CLITopic(rawValue: tail[0]) else { throw CLIUsageError(CLITopic.overview) }
            self = .help(target)
        case .version:
            guard tail.isEmpty else { throw CLIUsageError(topic.usage) }
            self = .version
        case .describe:
            guard tail.allSatisfy(EnvBoxValidation.isValidKey) else { throw CLIUsageError("变量名不合法。用法：" + topic.usage) }
            self = .describe(tail)
        case .exec: self = .exec(try ExecRequest(tail))
        }
    }
}
