import EnvBoxCore
import Foundation
import XCTest
@testable import EnvBoxUI

final class AppModelCommandTests: XCTestCase {
    // Never bootstrap the process-wide model. All profiles stay in memory; even an unexpected
    // save or refresh can neither access the login keychain nor start a real login shell.
    @MainActor private func makeModel(profiles: [EnvProfile] = [], active: UUID? = nil) -> AppModel {
        let home = FileManager.default.temporaryDirectory.appendingPathComponent("EnvBoxModel-\(UUID())", isDirectory: true)
        let model = AppModel(
            store: VaultStore(fileURL: home.appendingPathComponent("vault.envbox"), keyProvider: NoKeys()),
            environmentReader: NoEnvironment(),
            shellIntegration: ShellIntegrationService(homeDirectory: home, environment: [:])
        )
        model.payload = VaultPayload(profiles: profiles, activeProfileID: active, settings: AppSettings(
            autoRestoreActiveProfile: false, includeLoginShellEnvironment: false,
            hasCompletedFirstApply: false, launchAtLogin: false
        ))
        model.isBootstrapping = false
        model.isVaultUnlocked = true
        addTeardownBlock {
            XCTAssertFalse(FileManager.default.fileExists(atPath: home.path), "Model-only actions must not write a vault or shell file")
        }
        return model
    }

    @MainActor func testApplyRequiresAnExistingSelectionNotJustAnActiveProfile() async {
        let model = makeModel()
        XCTAssertFalse(model.canPerform(.applySelected))
        XCTAssertFalse(model.canPerform(.exportAll))
        model.perform(.applySelected)
        XCTAssertNil(model.sheet)

        let active = EnvProfile(name: "active")
        model.payload.profiles = [active]
        model.payload.activeProfileID = active.id
        let before = model.payload
        for selection in [SidebarSelection.system, .profile(UUID())] {
            model.select(selection)
            XCTAssertFalse(model.canPerform(.applySelected))
            model.perform(.applySelected)
            XCTAssertNil(model.sheet)
            XCTAssertEqual(model.payload, before)
        }
    }

    @MainActor func testApplyRoutesToSelectedProfileWithOrWithoutAnActiveProfile() async throws {
        let active = EnvProfile(name: "active"), selected = EnvProfile(name: "selected")
        for current in [nil, active.id] as [UUID?] {
            let model = makeModel(profiles: [active, selected], active: current)
            model.select(.profile(selected.id))
            XCTAssertTrue(model.canPerform(.applySelected))
            model.perform(.applySelected)
            let route = try XCTUnwrap(model.sheet)
            guard case .firstApply(let requestedID) = route.kind else { return XCTFail("Expected first-apply confirmation") }
            XCTAssertEqual(requestedID, selected.id)
            XCTAssertEqual(model.activeProfileID, current, "Requesting confirmation must not activate a profile")
            XCTAssertFalse(model.isApplying)
        }
    }

    @MainActor func testExportAndApplyCannotReplaceAnEditorDraft() async throws {
        let first = EnvProfile(name: "first"), second = EnvProfile(name: "second")
        let model = makeModel(profiles: [first, second], active: first.id)
        model.select(.profile(second.id))
        model.presentNewProfile(prefillSystem: true)
        let draft = try XCTUnwrap(model.sheet)
        model.handleOpenURL(URL(fileURLWithPath: "/not-read-while-editing.envbox"))
        XCTAssertEqual(model.sheet?.id, draft.id)
        XCTAssertNil(model.alert)
        XCTAssertEqual(model.toast?.style, .warning)
        for command in [MainWindowCommand.exportAll, .applySelected] {
            XCTAssertFalse(model.canPerform(command))
            model.perform(command)
            XCTAssertEqual(model.sheet?.id, draft.id, "Dispatch must preserve the presented editor instance")
        }
        guard case .newProfile(prefillSystem: true)? = model.sheet?.kind else { return XCTFail("Lost editor draft") }

        model.sheet = nil
        XCTAssertTrue(model.canPerform(.exportAll))
        model.perform(.exportAll)
        guard case .transfer(let route)? = model.sheet?.kind,
              case .export(let ids, _) = route.mode else { return XCTFail("Expected export after dismissing the editor") }
        XCTAssertEqual(ids, [first.id, second.id])
    }

    @MainActor func testHideAllAndRowExceptionsDoNotChangeShowByDefaultPreference() async {
        let systemSecret = SystemVariable(key: "SERVICE_TOKEN", value: "fixture")
        let systemOther = SystemVariable(key: "OTHER_PASSWORD", value: "fixture")
        let systemPublic = SystemVariable(key: "BUILD_KIND", value: "test")
        let profileSecret = EnvVariable(key: systemSecret.key, value: "fixture", isSecret: true)
        let profileOther = EnvVariable(key: "OTHER_SECRET", value: "fixture", isSecret: true)
        let profilePublic = EnvVariable(key: "BUILD_KIND", value: "test", isSecret: false)
        let model = makeModel(profiles: [EnvProfile(name: "selected", variables: [profileSecret, profileOther, profilePublic])])
        model.payload.settings.concealSensitiveValues = false
        let before = model.payload

        XCTAssertTrue(model.isRevealed(system: systemSecret))
        XCTAssertTrue(model.isRevealed(profile: profileSecret))
        model.toggleReveal(system: systemSecret)
        XCTAssertFalse(model.isRevealed(system: systemSecret))
        XCTAssertTrue(model.isRevealed(profile: profileSecret), "The same key in another source is independent")

        model.perform(.hideSensitive)
        XCTAssertFalse(model.revealAllSensitive)
        XCTAssertFalse(model.isRevealed(system: systemSecret))
        XCTAssertFalse(model.isRevealed(system: systemOther))
        XCTAssertFalse(model.isRevealed(profile: profileSecret))
        XCTAssertFalse(model.isRevealed(profile: profileOther))
        XCTAssertTrue(model.isRevealed(system: systemPublic))
        XCTAssertTrue(model.isRevealed(profile: profilePublic))

        model.toggleReveal(profile: profileSecret)
        XCTAssertTrue(model.isRevealed(profile: profileSecret))
        XCTAssertFalse(model.isRevealed(profile: profileOther))
        XCTAssertFalse(model.isRevealed(system: systemSecret))
        model.toggleReveal(system: systemOther)
        XCTAssertTrue(model.isRevealed(system: systemOther))
        XCTAssertFalse(model.isRevealed(system: systemSecret))
        model.toggleReveal(profile: profileSecret)
        XCTAssertFalse(model.isRevealed(profile: profileSecret))
        model.perform(.hideSensitive)
        XCTAssertFalse(model.isRevealed(system: systemOther), "Hide must clear a row opened after the previous hide")
        XCTAssertEqual(model.payload, before, "Visibility commands must not persist overrides or change preferences")
        XCTAssertFalse(model.hasUnsavedChanges)
    }
}

private struct NoKeys: VaultKeyProviding {
    func existingKey() throws -> VaultKey? {
        XCTFail("Unexpected vault key lookup")
        throw EnvBoxError.vaultLocked
    }
    func loadOrCreateKey() throws -> VaultKey {
        XCTFail("Unexpected vault key creation")
        throw EnvBoxError.vaultLocked
    }
}

private struct NoEnvironment: SystemEnvironmentReading {
    func capture(includeLoginShell: Bool) async -> EnvironmentSnapshot {
        XCTFail("Unexpected environment refresh")
        return EnvironmentSnapshot(variables: [], source: .processOnly)
    }
}
