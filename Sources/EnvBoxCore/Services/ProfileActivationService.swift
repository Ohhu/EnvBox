import Foundation

public struct ActivationReport: Sendable {
    public let appliedKeys: [String]
    public let staleKeys: [String]
    public let activationScriptURL: URL?
    public let warnings: [String]

    public init(appliedKeys: [String], staleKeys: [String], activationScriptURL: URL?, warnings: [String]) {
        self.appliedKeys = appliedKeys
        self.staleKeys = staleKeys
        self.activationScriptURL = activationScriptURL
        self.warnings = warnings
    }
}

/// Applies public variables to the user's launchd domain. Compensation only touches
/// successful writes; retired keys are deliberately not republished on failure.
public actor ProfileActivationService {
    typealias Run = @Sendable ([String], TimeInterval) async throws -> ProcessResult
    private let run: Run
    private let shellIntegration: ShellIntegrationService

    public init(launchctlURL: URL = URL(fileURLWithPath: "/bin/launchctl"), shellIntegration: ShellIntegrationService) {
        self.shellIntegration = shellIntegration
        self.run = { args, timeout in
            try await ProcessRunner.run(executable: launchctlURL, arguments: args, timeout: timeout, environment: [:])
        }
    }

    init(shellIntegration: ShellIntegrationService, run: @escaping Run) {
        self.shellIntegration = shellIntegration
        self.run = run
    }

    private func invoke(_ args: [String], before deadline: TimeInterval) async throws -> ProcessResult {
        let remaining = deadline - ProcessInfo.processInfo.systemUptime
        guard remaining > 0 else { throw EnvBoxError.activationFailed("操作超时，请重新应用配置") }
        let result = try await run(args, remaining)
        if result.timedOut { throw EnvBoxError.activationFailed("launchctl 超时，请重新应用配置") }
        return result
    }

    private func change(_ key: String, to value: String?, before deadline: TimeInterval) async throws {
        let args = value.map { ["setenv", key, $0] } ?? ["unsetenv", key]
        let result = try await invoke(args, before: deadline)
        guard result.status == 0 else { throw EnvBoxError.activationFailed("无法修改 \(key)（状态码 \(result.status)）") }
    }

    private func previousValue(_ key: String, before deadline: TimeInterval) async throws -> String? {
        let result = try await invoke(["getenv", key], before: deadline)
        // launchctl reports ESRCH for an unset name; some versions succeed with no output.
        if result.status == 3 || (result.status == 0 && result.stdout.isEmpty) { return nil }
        guard result.status == 0, result.stdout.last == 0x0a,
              let value = String(data: result.stdout.dropLast(), encoding: .utf8) else {
            throw EnvBoxError.activationFailed("无法读取 \(key) 的原值，未覆盖此项")
        }
        return value // strip only launchctl's own newline, not a value's whitespace
    }

    /// Revocation is best-effort across independent publication targets, but is a hard gate
    /// before any new publication. The caller retains ownership of all keys on a partial failure.
    private func revoke(_ keys: [String], before deadline: TimeInterval) async throws {
        var failures: [String] = []
        do { try await shellIntegration.removeActivationScript() }
        catch { failures.append(error.localizedDescription) }

        var failedKeys: [String] = []
        for key in keys {
            do { try await change(key, to: nil, before: deadline) }
            catch { failedKeys.append(key) }
        }
        if let first = failedKeys.first {
            failures.append("launchd 有 \(failedKeys.count) 个旧变量未能撤回（首项：\(first)）")
        }
        if !failures.isEmpty {
            throw EnvBoxError.activationFailed(failures.joined(separator: "；") + "；请修复后重试")
        }
    }

    public func activate(profile: EnvProfile, previousAppliedKeys: [String], writeShellActivation: Bool = true) async throws -> ActivationReport {
        let normalized = profile.normalized
        try EnvBoxValidation.validate(profile: profile)
        for key in previousAppliedKeys { try EnvBoxValidation.validateKey(key) }
        let enabled = normalized.publicVariables.sorted { $0.trimmedKey < $1.trimmedKey }
        let keys = enabled.map(\.trimmedKey)
        let stale = Set(previousAppliedKeys).subtracting(keys).sorted()
        let deadline = ProcessInfo.processInfo.systemUptime + 60
        try await revoke(stale, before: deadline)
        var changed: [(key: String, previous: String?)] = []
        do {
            for variable in enabled {
                let key = variable.trimmedKey
                let previous = try await previousValue(key, before: deadline)
                try await change(key, to: variable.value, before: deadline)
                changed.append((key, previous))
            }
            let url: URL?
            if writeShellActivation { url = try await shellIntegration.writeActivationScript(profile: normalized, staleKeys: stale) }
            else { url = nil }
            return ActivationReport(appliedKeys: keys, staleKeys: stale, activationScriptURL: url, warnings: [])
        } catch {
            let rollbackDeadline = ProcessInfo.processInfo.systemUptime + 30
            var incomplete = false
            for item in changed.reversed() {
                do { try await change(item.key, to: item.previous, before: rollbackDeadline) }
                catch { incomplete = true }
            }
            if incomplete { throw EnvBoxError.activationFailed("\(error.localizedDescription)；部分变量未能恢复，请重新应用或停用配置") }
            throw error
        }
    }

    public func deactivate(keys: [String]) async throws {
        for key in keys { try EnvBoxValidation.validateKey(key) }
        try await revoke(Set(keys).sorted(), before: ProcessInfo.processInfo.systemUptime + 30)
    }
}
