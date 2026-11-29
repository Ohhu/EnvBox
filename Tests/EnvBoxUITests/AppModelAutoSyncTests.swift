import CryptoKit
import Foundation
import XCTest
@testable import EnvBoxCore
@testable import EnvBoxUI

final class AppModelAutoSyncTests: XCTestCase {
    @MainActor private func fixture(_ profiles: [EnvProfile], active: EnvProfile?,
                                    pending: Bool = false, shellEnabled: Bool = false,
                                    writable: Bool = true) async throws -> Fixture {
        let home = FileManager.default.temporaryDirectory.appendingPathComponent("EnvBox-Sync-\(UUID())", isDirectory: true)
        try FileManager.default.createDirectory(at: home, withIntermediateDirectories: true)
        addTeardownBlock { try FileManager.default.removeItem(at: home) }
        let keys = FixtureKeys()
        let store = VaultStore(fileURL: home.appendingPathComponent("vault.envbox"), keyProvider: keys)
        let shell = ShellIntegrationService(homeDirectory: home, environment: [:])
        if shellEnabled { try await shell.install() }
        let published = Dictionary(uniqueKeysWithValues: (active?.publicVariables ?? []).map { ($0.key, $0.value) })
        let launch = FixtureLaunch(values: published, store: store)
        let service = ProfileActivationService(shellIntegration: shell) { args, _ in try await launch.call(args) }
        let model = AppModel(store: store, environmentReader: FixtureReader(), shellIntegration: shell, activationService: service)
        model.payload = VaultPayload(profiles: profiles, activeProfileID: active?.id,
                                     appliedKeys: published.keys.sorted(), appliedFingerprint: pending ? nil : active?.fingerprint(),
                                     settings: AppSettings(autoRestoreActiveProfile: false, includeLoginShellEnvironment: false,
                                                           hasCompletedFirstApply: true, shellIntegrationEnabled: shellEnabled,
                                                           launchAtLogin: false, hasAcknowledgedRestartHint: true))
        if writable { try await store.save(model.payload) } else { keys.setWritable(false) }
        model.shellStatus = await shell.status()
        model.isVaultUnlocked = true
        model.isBootstrapping = false
        return Fixture(model: model, store: store, shell: shell, launch: launch, keys: keys)
    }

    @MainActor private func drain(_ model: AppModel, file: StaticString = #filePath, line: UInt = #line) async {
        let saved = await model.flush()
        XCTAssertTrue(saved, file: file, line: line)
        XCTAssertFalse(model.hasPendingWork, file: file, line: line)
    }

    @MainActor func testDebouncedEditsPublishOnlyTheLastSavedProjectionWithoutSuccessToasts() async throws {
        var item = EnvVariable(key: "BUILD_MODE", value: "old")
        let profile = EnvProfile(name: "A", variables: [item])
        let f = try await fixture([profile], active: profile)
        let started = expectation(description: "automatic publication without manual save or apply")
        await f.launch.observeNextWrite(started)
        item.value = "intermediate"
        try f.model.saveVariable(item, profileID: profile.id)
        item.value = "final"
        try f.model.saveVariable(item, profileID: profile.id)
        XCTAssertTrue(f.model.isSyncingActiveProfile)
        await fulfillment(of: [started], timeout: 5)
        await drain(f.model)
        let calls = await f.launch.writes
        XCTAssertEqual(calls.map(\.args), [["setenv", "BUILD_MODE", "final"]])
        XCTAssertEqual(calls.first?.saved.activeProfile?.variables.first?.value, "final")
        XCTAssertEqual(calls.first?.saved.appliedFingerprint, profile.fingerprint(), "Edit saved before publication bookkeeping")
        XCTAssertFalse(f.model.activeProfileNeedsApply)
        XCTAssertFalse(f.model.isSyncingActiveProfile)
        XCTAssertNil(f.model.toast)
        let durable = try await f.store.load()
        XCTAssertEqual(durable.appliedFingerprint, durable.activeProfile?.fingerprint())
        XCTAssertTrue(durable.settings.hasAcknowledgedRestartHint)
    }

    @MainActor func testToggleDeleteSupplementAndReclassificationUpdateLaunchAndOptInShell() async throws {
        var item = EnvVariable(key: "BUILD_MODE", value: "public fixture")
        let removed = EnvVariable(key: "REMOVE_ME", value: "remove")
        let profile = EnvProfile(name: "A", variables: [item, removed])
        let f = try await fixture([profile], active: profile, shellEnabled: true)
        f.model.toggleVariable(item.id, profileID: profile.id)
        f.model.deleteVariable(removed.id, profileID: profile.id)
        await drain(f.model)
        var values = await f.launch.values
        XCTAssertEqual(values, [:])
        f.model.toggleVariable(item.id, profileID: profile.id)
        try f.model.saveVariable(EnvVariable(key: "EXTRA", value: "public"), profileID: profile.id)
        await drain(f.model)
        values = await f.launch.values
        XCTAssertEqual(values, ["BUILD_MODE": "public fixture", "EXTRA": "public"])
        item.isSecret = true
        item.value = "private-fixture-only"
        try f.model.saveVariable(item, profileID: profile.id)
        f.model.snapshot = EnvironmentSnapshot(variables: [SystemVariable(key: "IMPORTED", value: "public"),
                                                          SystemVariable(key: "TEST_TOKEN", value: "secret-import-fixture")], source: .processOnly)
        XCTAssertEqual(f.model.importSystemVariables(into: profile.id), 2)
        await drain(f.model)
        values = await f.launch.values
        XCTAssertEqual(values, ["EXTRA": "public", "IMPORTED": "public"])
        let writes = await f.launch.writes.map(\.args)
        XCTAssertFalse(writes.joined().contains(item.value))
        XCTAssertFalse(writes.joined().contains("secret-import-fixture"))
        let script = try String(contentsOf: f.shell.activationURL, encoding: .utf8)
        XCTAssertTrue(script.contains("unset BUILD_MODE"))
        XCTAssertFalse(script.contains(item.value))
        XCTAssertFalse(script.contains("TEST_TOKEN"))
        let durable = try await f.store.load()
        XCTAssertEqual(durable.appliedKeys, ["EXTRA", "IMPORTED"])
        XCTAssertEqual(durable.appliedFingerprint, durable.activeProfile?.fingerprint())
    }

    @MainActor func testInactiveMetadataSecretAndDisabledChangesNeverRepairAnUnrelatedMismatch() async throws {
        var item = EnvVariable(key: "PUBLIC", value: "old")
        var off = EnvVariable(key: "DISABLED", value: "old", isEnabled: false)
        var secret = EnvVariable(key: "SECRET", value: "old", isSecret: true)
        let a = EnvProfile(name: "A", variables: [item, off, secret]), b = EnvProfile(name: "B")
        for active in [a, nil] as [EnvProfile?] {
            let f = try await fixture([a, b], active: active, pending: true)
            item.note = "edited note"; off.value = "new disabled"; secret.value = "new private"
            for edit in [item, off, secret] { try f.model.saveVariable(edit, profileID: a.id) }
            try f.model.updateProfileMetadata(profileID: a.id, name: "Renamed", note: "", tint: .ocean, symbol: "star")
            try f.model.saveVariable(EnvVariable(key: "B", value: "inactive"), profileID: b.id)
            XCTAssertFalse(f.model.isSyncingActiveProfile)
            await drain(f.model)
            let calls = await f.launch.writes
            XCTAssertTrue(calls.isEmpty)
            XCTAssertEqual(f.model.activeProfileID, active?.id)
            XCTAssertEqual(f.model.activeProfileNeedsApply, active != nil)
        }
    }

    @MainActor func testFailedVaultWriteCannotPublishAndRetrySaveCanFinish() async throws {
        let a = EnvProfile(name: "A")
        let f = try await fixture([a], active: a, writable: false)
        try f.model.saveVariable(EnvVariable(key: "ADDED", value: "new"), profileID: a.id)
        let saved = await f.model.flush()
        XCTAssertFalse(saved)
        XCTAssertTrue(f.model.hasUnsavedChanges)
        XCTAssertFalse(f.model.isSyncingActiveProfile)
        let attempts = await f.launch.writes
        XCTAssertTrue(attempts.isEmpty)
        XCTAssertTrue(f.model.activeProfileNeedsApply)
        f.keys.setWritable(true)
        let retried = await f.model.saveNow(force: true)
        XCTAssertTrue(retried)
        let values = await f.launch.values
        XCTAssertEqual(values, ["ADDED": "new"])
        XCTAssertFalse(f.model.activeProfileNeedsApply)
    }

    @MainActor func testPostApplySaveFailureRetriesOnlyBookkeeping() async throws {
        let a = EnvProfile(name: "A")
        let f = try await fixture([a], active: a)
        let entered = expectation(description: "classified edit saved before environment write")
        let gate = FixtureGate(entered)
        await f.launch.pauseNextWrite(at: gate)
        try f.model.saveVariable(EnvVariable(key: "ADDED", value: "public"), profileID: a.id)
        let syncing = Task { await f.model.saveNow() }
        await fulfillment(of: [entered], timeout: 5)
        // Block atomic replacement of this fixture's vault until the simulated user retries.
        let file = f.store.fileURL, backup = file.deletingLastPathComponent().appendingPathComponent("prior.envbox")
        try FileManager.default.moveItem(at: file, to: backup)
        try FileManager.default.createDirectory(at: file, withIntermediateDirectories: false)
        await gate.release()
        let saved = await syncing.value
        XCTAssertFalse(saved)
        XCTAssertTrue(f.model.hasUnsavedChanges)
        XCTAssertFalse(f.model.activeProfileNeedsApply, "Environment succeeded; only vault bookkeeping failed")
        XCTAssertEqual(f.model.toast?.style, .warning)
        try FileManager.default.removeItem(at: file)
        try FileManager.default.moveItem(at: backup, to: file)
        let before = try await f.store.load()
        XCTAssertTrue(before.isActiveProfilePending)
        let retried = await f.model.saveNow(force: true)
        XCTAssertTrue(retried)
        let writes = await f.launch.writes
        XCTAssertEqual(writes.map(\.args), [["setenv", "ADDED", "public"]])
        let durable = try await f.store.load()
        XCTAssertFalse(durable.isActiveProfilePending)
        XCTAssertEqual(durable.appliedKeys, ["ADDED"])
    }

    @MainActor func testMatchingManualRequestAndRapidRevertDoNotRepublish() async throws {
        var item = EnvVariable(key: "MODE", value: "initial")
        let a = EnvProfile(name: "A", variables: [item])
        let f = try await fixture([a], active: a)
        item.value = "intermediate"
        try f.model.saveVariable(item, profileID: a.id)
        item.value = "initial"
        try f.model.saveVariable(item, profileID: a.id)
        await drain(f.model)
        let reverted = await f.launch.writes
        XCTAssertTrue(reverted.isEmpty)
        let entered = expectation(description: "same activation requested while already in flight")
        let gate = FixtureGate(entered)
        await f.launch.pauseNextWrite(at: gate)
        item.value = "final"
        try f.model.saveVariable(item, profileID: a.id)
        let syncing = Task { await f.model.saveNow() }
        await fulfillment(of: [entered], timeout: 5)
        f.model.requestApply(a.id)
        await gate.release()
        _ = await syncing.value
        await drain(f.model)
        let writes = await f.launch.writes
        XCTAssertEqual(writes.map(\.args), [["setenv", "MODE", "final"]])
        XCTAssertNil(f.model.toast)
    }

    @MainActor func testFailedPublicationStaysPendingUntilAnEffectiveEditOrManualRetry() async throws {
        let stale = EnvVariable(key: "STALE", value: "old")
        let a = EnvProfile(name: "A", variables: [stale])
        let f = try await fixture([a], active: a)
        await f.launch.failNextWrite(to: "NEW")
        var added = EnvVariable(key: "NEW", value: "new")
        f.model.deleteVariable(stale.id, profileID: a.id)
        try f.model.saveVariable(added, profileID: a.id)
        await drain(f.model)
        let durable = try await f.store.load()
        XCTAssertEqual(durable.appliedKeys, ["STALE"], "Retain cleanup ownership across failure")
        XCTAssertTrue(durable.isActiveProfilePending)
        XCTAssertFalse(f.model.isSyncingActiveProfile)
        XCTAssertEqual(f.model.toast?.style, .warning)
        let before = await f.launch.writes.count
        added.note = "only metadata"
        try f.model.saveVariable(added, profileID: a.id)
        await drain(f.model)
        let after = await f.launch.writes.count
        XCTAssertEqual(after, before)
        f.model.requestApply(a.id)
        await drain(f.model)
        let values = await f.launch.values
        XCTAssertEqual(values, ["NEW": "new"])
        XCTAssertFalse(f.model.activeProfileNeedsApply)
    }

    @MainActor func testFailedSwitchOrDeactivationPreservesOnePendingPrivacyEdit() async throws {
        for switching in [false, true] {
            var item = EnvVariable(key: "RECLASSIFIED", value: "previously public")
            let a = EnvProfile(name: "A", variables: [item])
            let b = EnvProfile(name: "B", variables: [EnvVariable(key: "NEW", value: "inactive")])
            let f = try await fixture([a, b], active: a)
            await f.launch.failNextWrite(to: item.key)
            item.isSecret = true; item.value = "private fixture"
            try f.model.saveVariable(item, profileID: a.id)
            if switching { f.model.requestApply(b.id) } else { f.model.requestDeactivate() }
            await drain(f.model)
            let writes = await f.launch.writes
            XCTAssertEqual(writes.map(\.args), [["unsetenv", item.key], ["unsetenv", item.key]])
            let values = await f.launch.values
            XCTAssertTrue(values.isEmpty)
            let durable = try await f.store.load()
            XCTAssertEqual(durable.activeProfileID, a.id)
            XCTAssertEqual(durable.appliedKeys, [])
            XCTAssertFalse(durable.isActiveProfilePending)
            XCTAssertTrue(f.model.alert != nil, "Quiet automatic recovery must not hide the failed user operation")
        }
    }

    @MainActor func testRevocationTargetsAreIndependentAndPublicationWaitsForCompleteCleanup() async throws {
        for deactivating in [false, true] {
            for (blockedFile, blockedKey) in [(true, false), (false, true), (true, true)] {
                let first = EnvVariable(key: "A_OLD", value: "old A")
                var last = EnvVariable(key: "Z_PRIVATE", value: "previously public")
                let a = EnvProfile(name: "A", variables: [first, last])
                let f = try await fixture([a], active: a, shellEnabled: true)
                let script = f.shell.activationURL
                if blockedFile {
                    // unlink(2) must refuse this directory, regardless of the test user's permissions.
                    try FileManager.default.createDirectory(at: script, withIntermediateDirectories: true)
                } else {
                    _ = try await f.shell.writeActivationScript(profile: a, staleKeys: [])
                }
                if blockedKey { await f.launch.failNextWrite(to: first.key) }
                if deactivating {
                    f.model.requestDeactivate()
                } else {
                    f.model.deleteVariable(first.id, profileID: a.id)
                    last.isSecret = true; last.value = "never publish this fixture"
                    try f.model.saveVariable(last, profileID: a.id)
                    try f.model.saveVariable(EnvVariable(key: "NEW", value: "new"), profileID: a.id)
                }
                await drain(f.model)
                let failed = try await f.store.load()
                XCTAssertEqual(failed.activeProfileID, a.id)
                XCTAssertEqual(failed.appliedKeys, [first.key, last.key], "Keep retry ownership even after partial revocation")
                XCTAssertTrue(failed.isActiveProfilePending)
                let attempts = await f.launch.writes.map(\.args)
                XCTAssertEqual(attempts, [["unsetenv", first.key], ["unsetenv", last.key]])
                let remaining = await f.launch.values
                XCTAssertEqual(remaining, blockedKey ? [first.key: first.value] : [:])
                XCTAssertEqual(FileManager.default.fileExists(atPath: script.path), blockedFile)

                if blockedFile { try FileManager.default.removeItem(at: script) }
                f.model.alert = nil
                if deactivating { f.model.requestDeactivate() } else { f.model.requestApply(a.id) }
                await drain(f.model)
                let recovered = try await f.store.load()
                XCTAssertEqual(recovered.activeProfileID, deactivating ? nil : a.id)
                XCTAssertEqual(recovered.appliedKeys, deactivating ? [] : ["NEW"])
                XCTAssertFalse(recovered.isActiveProfilePending)
                let values = await f.launch.values
                XCTAssertEqual(values, deactivating ? [:] : ["NEW": "new"])
                let writes = await f.launch.writes.map(\.args)
                XCTAssertEqual(writes.filter { $0[0] == "setenv" }, deactivating ? [] : [["setenv", "NEW", "new"]])
                if !deactivating {
                    let recoveredScript = try String(contentsOf: script, encoding: .utf8)
                    XCTAssertFalse(recoveredScript.contains(last.value))
                }
            }
        }
    }

    @MainActor func testLegacyRevocationFailureIsRetriedOnFlushWithoutPublishing() async throws {
        let a = EnvProfile(name: "A", variables: [EnvVariable(key: "KEEP", value: "public")])
        let f = try await fixture([a], active: a)
        f.model.payload.appliedKeys.append("RETIRED")
        await f.launch.failNextWrite(to: "RETIRED")
        let first = await f.model.saveNow(force: true)
        XCTAssertFalse(first)
        XCTAssertTrue(f.model.hasUnsavedChanges)
        await drain(f.model)
        let writes = await f.launch.writes
        XCTAssertEqual(writes.map(\.args), [["unsetenv", "RETIRED"], ["unsetenv", "RETIRED"]])
        let durable = try await f.store.load()
        XCTAssertEqual(durable.appliedKeys, ["KEEP"])
        XCTAssertTrue(durable.isActiveProfilePending, "Revocation alone is not a full apply")
    }

    @MainActor func testHintDismissalsPersistIndependentlyAndNeverInstallOrRemoveShellIntegration() async throws {
        var item = EnvVariable(key: "BUILD_MODE", value: "initial")
        let a = EnvProfile(name: "A", variables: [item])
        let f = try await fixture([a], active: a)
        f.model.restoreUsageHints()
        XCTAssertTrue(f.model.showsRestartHint)
        XCTAssertTrue(f.model.showsShellHint)
        f.model.dismissHint(.shell)
        await drain(f.model)
        var settings = try await f.store.load().settings
        XCTAssertTrue(settings.hasDismissedShellHint)
        XCTAssertFalse(settings.hasAcknowledgedRestartHint)
        XCTAssertTrue(f.model.showsRestartHint)
        XCTAssertFalse(f.model.showsShellHint)
        f.model.dismissHint(.restart)
        item.value = "modified"
        try f.model.saveVariable(item, profileID: a.id)
        await drain(f.model)
        f.model.payload = try await f.store.load()
        XCTAssertFalse(f.model.showsRestartHint)
        XCTAssertFalse(f.model.showsShellHint)
        var shellStatus = await f.shell.status()
        XCTAssertFalse(shellStatus.isInstalled)

        f.model.restoreUsageHints()
        await drain(f.model)
        settings = try await f.store.load().settings
        XCTAssertFalse(settings.hasDismissedShellHint)
        XCTAssertFalse(settings.hasAcknowledgedRestartHint)
        XCTAssertTrue(f.model.showsRestartHint)
        XCTAssertTrue(f.model.showsShellHint)
        // An installed hook under the temporary home is equally independent of the hint.
        try await f.shell.install()
        await f.model.refreshShellStatus()
        let rc = try Data(contentsOf: f.shell.rcURL)
        f.model.dismissHint(.shell)
        f.model.restoreUsageHints()
        await drain(f.model)
        shellStatus = await f.shell.status()
        XCTAssertTrue(shellStatus.isInstalled)
        XCTAssertFalse(f.model.showsShellHint)
        let after = try Data(contentsOf: f.shell.rcURL)
        XCTAssertEqual(rc, after)
    }

    @MainActor func testEditDuringFirstActivationIsSavedAndReconciledAfterTheProfileBecomesActive() async throws {
        var item = EnvVariable(key: "NEW", value: "first")
        let a = EnvProfile(name: "A", variables: [item])
        let f = try await fixture([a], active: nil)
        let entered = expectation(description: "first apply reached fake launchctl")
        let gate = FixtureGate(entered)
        await f.launch.pauseNextWrite(at: gate)
        f.model.requestApply(a.id)
        await fulfillment(of: [entered], timeout: 5)
        XCTAssertTrue(f.model.hasPendingWork, "Quit must wait even before activation bookkeeping changes")
        XCTAssertNil(f.model.activeProfileID)
        item.value = "second"
        try f.model.saveVariable(item, profileID: a.id)
        let quitting = Task { await f.model.flush() }
        await gate.release()
        let saved = await quitting.value
        XCTAssertTrue(saved)
        let writes = await f.launch.writes
        XCTAssertEqual(writes.map(\.args), [["setenv", "NEW", "first"], ["setenv", "NEW", "second"]])
        XCTAssertEqual(writes.last?.saved.activeProfile?.variables.first?.value, "second")
        let durable = try await f.store.load()
        XCTAssertEqual(durable.activeProfileID, a.id)
        XCTAssertFalse(durable.isActiveProfilePending)
    }

    @MainActor func testSwitchDeactivateAndDeleteWinOverOlderInflightAutoApplication() async throws {
        for action in ["switch", "deactivate", "delete"] {
            var item = EnvVariable(key: "A_MODE", value: "initial")
            let a = EnvProfile(name: "A", variables: [item])
            let b = EnvProfile(name: "B", variables: [EnvVariable(key: "B_MODE", value: "selected")])
            let f = try await fixture([a, b], active: a)
            let entered = expectation(description: "auto apply before " + action)
            let gate = FixtureGate(entered)
            await f.launch.pauseNextWrite(at: gate)
            item.value = "older"
            try f.model.saveVariable(item, profileID: a.id)
            let first = Task { await f.model.saveNow() }
            await fulfillment(of: [entered], timeout: 5)
            item.value = "latest"
            try f.model.saveVariable(item, profileID: a.id)
            var deletion: Task<Void, Never>?
            switch action {
            case "switch": f.model.requestApply(b.id)
            case "deactivate": f.model.requestDeactivate()
            default: deletion = Task { await f.model.deleteProfile(a.id) }
            }
            let quitting = Task { await f.model.flush() }
            await gate.release()
            _ = await first.value
            _ = await deletion?.value
            let saved = await quitting.value
            XCTAssertTrue(saved)
            await drain(f.model)
            let durable = try await f.store.load()
            let values = await f.launch.values
            XCTAssertEqual(values, action == "switch" ? ["B_MODE": "selected"] : [:])
            XCTAssertEqual(durable.activeProfileID, action == "switch" ? b.id : nil)
            XCTAssertFalse(durable.isActiveProfilePending)
            if action == "delete" { XCTAssertNil(durable.profile(id: a.id)) }
        }
    }
}

private struct Fixture {
    let model: AppModel
    let store: VaultStore
    let shell: ShellIntegrationService
    let launch: FixtureLaunch
    let keys: FixtureKeys
}

private final class FixtureKeys: VaultKeyProviding, @unchecked Sendable {
    private let key = VaultKey(id: "fixture", key: SymmetricKey(size: .bits256))
    private let lock = NSLock()
    private var writable = true
    func setWritable(_ value: Bool) { lock.withLock { writable = value } }
    func existingKey() throws -> VaultKey? { key }
    func loadOrCreateKey() throws -> VaultKey {
        guard lock.withLock({ writable }) else { throw EnvBoxError.vaultLocked }
        return key
    }
}

private struct FixtureReader: SystemEnvironmentReading {
    func capture(includeLoginShell: Bool) async -> EnvironmentSnapshot { EnvironmentSnapshot(variables: [], source: .processOnly) }
}

private actor FixtureGate {
    let entered: XCTestExpectation
    private var continuation: CheckedContinuation<Void, Never>?
    private var released = false
    init(_ entered: XCTestExpectation) { self.entered = entered }
    func pause() async {
        entered.fulfill()
        if !released { await withCheckedContinuation { continuation = $0 } }
    }
    func release() { released = true; continuation?.resume(); continuation = nil }
}

/// No process execution. Each recorded write includes what a fresh vault read saw before it.
private actor FixtureLaunch {
    struct Write { let args: [String]; let saved: VaultPayload }
    private(set) var values: [String: String]
    private(set) var writes: [Write] = []
    private let store: VaultStore
    private var gate: FixtureGate?
    private var nextWrite: XCTestExpectation?
    private var failedKey: String?
    init(values: [String: String], store: VaultStore) { self.values = values; self.store = store }
    func pauseNextWrite(at gate: FixtureGate) { self.gate = gate }
    func observeNextWrite(_ expectation: XCTestExpectation) { nextWrite = expectation }
    func failNextWrite(to key: String) { failedKey = key }
    func call(_ args: [String]) async throws -> ProcessResult {
        let key = args[1]
        var status: Int32 = 0, output = Data()
        if args[0] == "getenv" {
            if let value = values[key] { output = Data((value + "\n").utf8) } else { status = 3 }
        } else {
            let saved = try await store.load()
            writes.append(Write(args: args, saved: saved))
            nextWrite?.fulfill(); nextWrite = nil
            if let hold = gate { gate = nil; await hold.pause() }
            if failedKey == key { failedKey = nil; status = 1 }
            else if args[0] == "setenv" { values[key] = args[2] }
            else { values.removeValue(forKey: key) }
        }
        return ProcessResult(status: status, stdout: output, stderr: Data(), timedOut: false)
    }
}
