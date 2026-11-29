import Foundation
import Testing
@testable import EnvBoxCore

@Suite("Models")
struct ModelTests {
    @Test func hintPreferencesSurviveReloadAndOlderVaults() throws {
        let old = try JSONDecoder().decode(AppSettings.self, from: Data(#"{"hasAcknowledgedRestartHint":true}"#.utf8))
        #expect(old.hasAcknowledgedRestartHint)
        #expect(!old.hasDismissedShellHint)
        var hidden = old
        hidden.hasDismissedShellHint = true
        let reloaded = try JSONDecoder().decode(AppSettings.self, from: JSONEncoder().encode(hidden))
        #expect(reloaded == hidden)
    }

    @Test func fingerprintChangesWithEnabledValuesOnly() {
        var profile = sampleProfile(variables: [
            EnvVariable(key: "A", value: "1", isEnabled: true),
            EnvVariable(key: "B", value: "2", isEnabled: false)
        ])
        let original = profile.fingerprint()
        profile.variables[1].value = "3"
        #expect(profile.fingerprint() == original)
        profile.variables[0].value = "2"
        #expect(profile.fingerprint() != original)
    }

    @Test func upgradingOrReclassifyingRetiresOnlyOwnedKeys() {
        var profile = sampleProfile()
        var payload = VaultPayload(profiles: [profile], activeProfileID: profile.id,
                                   appliedKeys: ["API_BASE_URL", "API_TOKEN"])
        #expect(payload.retiredAppliedKeys == ["API_TOKEN"])
        let before = profile.fingerprint()
        profile.variables[0].isSecret = true
        #expect(profile.fingerprint() != before)
        payload.profiles = [profile]
        #expect(payload.retiredAppliedKeys == ["API_BASE_URL", "API_TOKEN"])
    }

    @Test func pendingState() {
        var profile = sampleProfile()
        var payload = VaultPayload(profiles: [profile])
        payload.activeProfileID = profile.id
        payload.appliedFingerprint = profile.fingerprint()
        #expect(!payload.isActiveProfilePending)
        profile.variables[0].value = "changed"
        payload.profiles = [profile]
        #expect(payload.isActiveProfilePending)
    }

    @Test func removingManagedBlockWithMalformedMarkers() {
        let content = "before\n\(ShellIntegrationMarkers.start)\nfoo\n"
        #expect(ShellIntegrationService.hasMalformedManagedBlock(in: content))
        let lines = ShellIntegrationService.removingManagedBlock(from: content)
        #expect(lines.joined(separator: "\n") == content)
    }
}
