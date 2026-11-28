import Foundation
import Testing
@testable import EnvBoxCore

@Suite("Vault-backed CLI")
struct ActiveEnvironmentTests {
    private func active(value: String = "demo-only") throws -> ActiveEnvironment {
        let p = sampleProfile(variables: [
            EnvVariable(key: "SERVICE", value: "local"),
            EnvVariable(key: "TOKEN", value: value, isSecret: true),
            EnvVariable(key: "OFF", value: "disabled", isEnabled: false, isSecret: true)
        ])
        let other = sampleProfile(name: "other", variables: [EnvVariable(key: "OTHER", value: "other-secret", isSecret: true)])
        return try ActiveEnvironment(payload: VaultPayload(profiles: [p, other], activeProfileID: p.id, appliedKeys: ["REMOVED"]))
    }

    @Test func metadataDoesNotFingerprintSecrets() throws {
        let description = try active().describe(keys: ["TOKEN", "MISSING"])
        let rows = try #require(description["vars"] as? [[String: Any]])
        #expect(rows.count == 1)
        #expect(Set(rows[0].keys) == ["name", "isSecret"])
        #expect(description["missing"] as? [String] == ["MISSING"])
        let rotated = try active(value: "rotated").describe(keys: [])
        #expect((rotated["generation"] as? String) == (description["generation"] as? String))
    }

    @Test func processReceivesOnlyExplicitStdinAndPublicEnvironment() async throws {
        let value = "测试'\"$()\r\nlast\n"
        let environment = try active(value: value)
        let base = ["TOKEN": "inherited", "OFF": "inherited", "OTHER": "inherited", "REMOVED": "inherited", "SERVICE": "old"]
        #expect(environment.childEnvironment(inheriting: base) == ["SERVICE": "local"])
        // cmp reads the delivered bytes without printing them. argv is a public fixture path.
        let dir = try makeTemporaryDirectory()
        defer { try? FileManager.default.removeItem(at: dir) }
        let fixture = dir.appendingPathComponent("expected bytes")
        try Data(value.utf8).write(to: fixture)
        let request = try ExecRequest(["--secret-stdin", "TOKEN", "--", "/usr/bin/cmp", "-", fixture.path])
        let result = try await environment.execute(request, inheriting: base)
        #expect(result.exitCode == 0)
    }

    @Test func validatesSelectionBeforeSpawning() async throws {
        #expect(throws: EnvBoxError.self) { try ActiveEnvironment(payload: .empty()) }
        for args in [["--secret-stdin"], ["--secret-stdin", "K", "/bin/true"], ["--secret-stdin", "K", "--"],
                     ["--secret-stdin", "K", "--secret-stdin", "T", "--", "/bin/true"], ["--secret-stdin", "A=B", "--", "/bin/true"]] {
            #expect(throws: CLIUsageError.self) { try ExecRequest(args) }
        }
        for key in ["OFF", "SERVICE", "MISSING", "OTHER"] {
            let request = try ExecRequest(["--secret-stdin", key, "--", "/bin/true"])
            await #expect(throws: EnvBoxError.self) { try await active().execute(request, inheriting: [:]) }
        }
    }

    @Test func emptySecretStillClosesStdinAndStatusIsPreserved() async throws {
        let request = try ExecRequest(["--secret-stdin", "TOKEN", "--", "/bin/sh", "-c", "[ -z \"$(cat)\" ] && exit 17"])
        let result = try await active(value: "").execute(request, inheriting: ["PATH": "/bin:/usr/bin"])
        #expect(result.exitCode == 17)
    }

    @Test func forwardsLargeStreamsWithoutTruncation() async throws {
        let dir = try makeTemporaryDirectory()
        defer { try? FileManager.default.removeItem(at: dir) }
        let source = dir.appendingPathComponent("source")
        let out = dir.appendingPathComponent("stdout")
        let err = dir.appendingPathComponent("stderr")
        let bytes = Data(repeating: 0x71, count: 256 * 1024 + 1)
        try bytes.write(to: source)
        try Data().write(to: out)
        try Data().write(to: err)
        let stdout = try FileHandle(forWritingTo: out), stderr = try FileHandle(forWritingTo: err)
        defer { try? stdout.close(); try? stderr.close() }
        let cmd = try ExecRequest(["--", "/bin/sh", "-c", #"/bin/cat "$1"; /bin/cat "$1" >&2"#, "test", source.path])
        let result = try await active().execute(cmd, inheriting: [:], stdout: stdout, stderr: stderr)
        #expect(result.exitCode == 0)
        #expect(try Data(contentsOf: out) == bytes)
        #expect(try Data(contentsOf: err) == bytes)
    }

    @Test func helpAndInvalidArgumentsAreParsedBeforeOpeningTheVault() throws {
        for args in [["help", "exec"], ["exec", "--help"]] {
            guard case .help(.exec) = try CLICommand(args) else { Issue.record("expected exec help"); return }
        }
        for args in [["version", "extra"], ["help", "typo"], ["describe", "--bad"], ["exec", "--timeout", "nan", "--", "cmd"]] {
            #expect(throws: CLIUsageError.self) { try CLICommand(args) }
        }
        guard case .exec(let request) = try CLICommand(["exec", "--", "client", "--help"]) else { Issue.record("expected exec"); return }
        #expect(request.arguments == ["client", "--help"])
    }

    @Test func timeoutStillTerminatesChild() async throws {
        let request = try ExecRequest(["--timeout", "0.5", "--", "/bin/sleep", "5"])
        let result = try await active().execute(request, inheriting: [:])
        #expect(result.timedOut && result.exitCode != 0)
    }
}
