import Foundation
import Testing
@testable import EnvBoxCore

private actor LaunchEnvironment {
    private var values = ["A": "original A\n", "C": "user-owned", "OLD": "retired"]
    private var writes: [String] = []
    let failAt: String

    init(failAt: String) { self.failAt = failAt }

    func call(_ args: [String]) -> ProcessResult {
        let op = args[0], key = args[1]
        var output = Data()
        var status: Int32 = 0
        if op == "getenv" {
            if let value = values[key] { output = Data((value + "\n").utf8) }
            else { status = 3 }
        } else if key == failAt {
            status = 1
        } else {
            writes.append(key)
            if op == "setenv" { values[key] = args[2] }
            else { values.removeValue(forKey: key) }
        }
        return ProcessResult(status: status, stdout: output, stderr: Data(), timedOut: false)
    }

    func snapshot() -> ([String: String], [String]) { (values, writes) }
}

@Suite("Activation failure recovery")
struct ProfileActivationTests {
    @Test(arguments: ["OLD", "B", "never"])
    func changesOnlyConfirmedWrites(failAt: String) async throws {
        let home = try makeTemporaryDirectory()
        defer { try? FileManager.default.removeItem(at: home) }
        let launch = LaunchEnvironment(failAt: failAt)
        let service = ProfileActivationService(shellIntegration: ShellIntegrationService(homeDirectory: home)) { args, _ in
            await launch.call(args)
        }
        let profile = sampleProfile(variables: [
            EnvVariable(key: "A", value: "public A"), EnvVariable(key: "B", value: "public B"),
            EnvVariable(key: "C", value: "public C"), EnvVariable(key: "SECRET", value: "fixture", isSecret: true)
        ])
        if failAt == "never" {
            let report = try await service.activate(profile: profile, previousAppliedKeys: ["OLD"], writeShellActivation: false)
            #expect(report.appliedKeys == ["A", "B", "C"])
            let (values, writes) = await launch.snapshot()
            #expect(writes == ["OLD", "A", "B", "C"])
            #expect(values == ["A": "public A", "B": "public B", "C": "public C"])
        } else {
            await #expect(throws: EnvBoxError.self) {
                try await service.activate(profile: profile, previousAppliedKeys: ["OLD"], writeShellActivation: false)
            }
            let (values, writes) = await launch.snapshot()
            #expect(values["A"] == "original A\n" && values["C"] == "user-owned")
            #expect(writes == (failAt == "OLD" ? [] : ["OLD", "A", "A"]))
        }
    }
}
