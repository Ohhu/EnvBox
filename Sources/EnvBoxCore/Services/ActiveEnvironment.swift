import CryptoKit
import Foundation

/// An invocation reads one vault snapshot; the shell activation file is never an input.
public struct ActiveEnvironment {
    private let payload: VaultPayload
    private let profile: EnvProfile

    public init(payload: VaultPayload) throws {
        guard let active = payload.activeProfile else {
            throw EnvBoxError.activeEnvironmentUnavailable("请先在 EnvBox 中激活配置")
        }
        self.payload = payload
        self.profile = active
    }

    public func describe(keys: [String]) -> [String: Any] {
        let selected = Set(keys)
        let entries = profile.enabledVariables.sorted { $0.trimmedKey < $1.trimmedKey }
            .filter { selected.isEmpty || selected.contains($0.trimmedKey) }
        let names = Set(entries.map(\.trimmedKey))
        let vars: [[String: Any]] = entries.map { entry in
            var row: [String: Any] = ["name": entry.trimmedKey, "isSecret": entry.isSecret]
            if !entry.isSecret {
                row["length"] = entry.value.utf8.count
                let digest = SHA256.hash(data: Data(entry.value.utf8))
                row["fingerprint"] = "sha256:" + digest.prefix(8).map { String(format: "%02x", $0) }.joined()
            }
            return row
        }
        return ["available": true, "profile": profile.name, "generation": String(profile.fingerprint().prefix(12)),
                "vars": vars, "count": vars.count, "missing": keys.filter { !names.contains($0) }]
    }

    func childEnvironment(inheriting base: [String: String]) -> [String: String] {
        // Older terminals can still contain secrets from a different profile or a previous apply.
        var env = base
        for key in payload.appliedKeys { env.removeValue(forKey: key) }
        for stored in payload.profiles {
            for variable in stored.variables where variable.isSecret || stored.id == profile.id {
                env.removeValue(forKey: variable.trimmedKey)
            }
        }
        for variable in profile.publicVariables { env[variable.trimmedKey] = variable.value }
        return env
    }

    public func execute(_ request: ExecRequest, inheriting base: [String: String] = ProcessInfo.processInfo.environment,
                        stdout: FileHandle = .standardOutput, stderr: FileHandle = .standardError) async throws -> GroupProcessResult {
        let entries = profile.enabledVariables
        for key in request.requiredKeys where !entries.contains(where: { $0.trimmedKey == key }) {
            throw EnvBoxError.activeEnvironmentUnavailable("配置中没有已启用的 \(key)")
        }
        var input: Data?
        if let key = request.secretKey {
            guard let item = entries.first(where: { $0.trimmedKey == key && $0.isSecret }) else {
                throw EnvBoxError.activeEnvironmentUnavailable("配置中没有已启用的敏感项 \(key)")
            }
            input = Data(item.value.utf8) // An empty value still replaces stdin with an empty pipe.
        }
        let env = childEnvironment(inheriting: base)
        let program = request.arguments[0]
        let executable: URL
        if program.contains("/") {
            executable = URL(fileURLWithPath: program)
        } else {
            let paths = (env["PATH"] ?? "/usr/bin:/bin").split(separator: ":").filter { $0.hasPrefix("/") }
            guard let url = paths.lazy.map({ URL(fileURLWithPath: String($0)).appendingPathComponent(program) })
                .first(where: { FileManager.default.isExecutableFile(atPath: $0.path) }) else {
                throw EnvBoxError.processFailed("找不到指定的可执行程序")
            }
            executable = url
        }
        return try await GroupProcessRunner.run(executable: executable, arguments: Array(request.arguments.dropFirst()),
                                                environment: env, input: input, timeout: request.timeout, stdout: stdout, stderr: stderr)
    }
}

public struct ExecRequest {
    public let arguments: [String]
    public let secretKey: String?
    let requiredKeys: [String]
    let timeout: TimeInterval

    public init(_ tokens: [String]) throws {
        let usage = CLIUsageError("用法：" + CLITopic.exec.usage)
        var rest = tokens[...]
        var secret: String?
        var required: [String] = []
        var duration: TimeInterval = 60
        var delimited = false
        while let flag = rest.first, flag.hasPrefix("-") {
            rest = rest.dropFirst()
            if flag == "--" { delimited = true; break }
            if flag == "--login" || flag == "-l" {
                throw CLIUsageError("macOS exec 不加载登录 Shell；请使用激活配置中的普通变量")
            }
            guard let value = rest.first else { throw usage }
            switch flag {
            case "--secret-stdin":
                guard secret == nil, EnvBoxValidation.isValidKey(value) else { throw usage }
                secret = value
            case "--required-key":
                guard EnvBoxValidation.isValidKey(value) else { throw usage }
                required.append(value)
            case "--timeout":
                guard let t = TimeInterval(value), t.isFinite, (0.5...600).contains(t) else { throw usage }
                duration = t
            default: throw usage // No implicit login shell: startup files can re-export old secrets.
            }
            rest = rest.dropFirst()
        }
        guard let program = rest.first, !program.isEmpty, secret == nil || delimited else { throw usage }
        self.arguments = Array(rest)
        self.secretKey = secret
        self.requiredKeys = required
        self.timeout = duration
    }
}
