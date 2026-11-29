import AppKit
import EnvBoxCore
import SwiftUI

/// Only the main scene publishes this value. Settings and MenuBarExtra never target a background window.
private struct MainWindowModelKey: FocusedValueKey {
    typealias Value = AppModel
}

extension FocusedValues {
    var envBoxMainModel: AppModel? {
        get { self[MainWindowModelKey.self] }
        set { self[MainWindowModelKey.self] = newValue }
    }
}

enum MainWindowCommand: String {
    case newProfile = "新建配置…"
    case importProfiles = "导入加密配置…"
    case exportAll = "导出全部配置…"
    case search = "查找变量"
    case refresh = "刷新系统环境"
    case applySelected = "应用所选配置"
    case deactivate = "停用当前配置"
    case hideSensitive = "隐藏所有敏感值"

    var symbol: String {
        switch self {
        case .newProfile: return "plus"
        case .importProfiles: return "square.and.arrow.down"
        case .exportAll: return "square.and.arrow.up"
        case .search: return "magnifyingglass"
        case .refresh: return "arrow.clockwise"
        case .applySelected: return "bolt"
        case .deactivate: return "stop.circle"
        case .hideSensitive: return "eye.slash"
        }
    }
}

extension AppModel {
    var hasBlockingPresentation: Bool {
        sheet != nil || alert != nil || pendingDeletion != nil || isChoosingImportFile
    }

    /// Check native dismissal/presentation transitions at dispatch, not in observed enablement.
    var hasNativeModal: Bool {
        NSApp?.modalWindow != nil || NSApp?.keyWindow?.attachedSheet != nil || NSApp?.keyWindow?.sheetParent != nil
    }

    func canPerform(_ command: MainWindowCommand) -> Bool {
        guard !hasBlockingPresentation, !isBootstrapping else { return false }
        switch command {
        case .newProfile: return isVaultUnlocked && payload.profiles.count < VaultPayload.maxProfiles
        case .importProfiles: return isVaultUnlocked
        case .exportAll: return isVaultUnlocked && !payload.profiles.isEmpty
        case .search, .hideSensitive: return true
        case .refresh: return !isRefreshingEnvironment
        case .applySelected: return isVaultUnlocked && !isApplying && selectedProfile != nil
        case .deactivate: return isVaultUnlocked && !isApplying && activeProfile != nil
        }
    }

    func perform(_ command: MainWindowCommand) {
        guard canPerform(command), !hasNativeModal else { return }
        switch command {
        case .newProfile: presentNewProfile()
        case .importProfiles: presentImportPanel()
        case .exportAll: presentExportAll()
        case .search: searchFocusRequest &+= 1
        case .refresh: Task { await refreshSystemEnvironment() }
        case .applySelected: applySelectedProfile()
        case .deactivate: requestDeactivate()
        case .hideSensitive: hideAllSensitiveValues()
        }
    }
}

struct MainCommandButton: View {
    let command: MainWindowCommand
    let model: AppModel?

    var body: some View {
        Button { model?.perform(command) } label: {
            Label(command.rawValue, systemImage: command.symbol)
        }
        .disabled(model?.canPerform(command) != true)
        .help(command.rawValue)
    }
}

enum DeletionRequest {
    case profile(id: UUID, name: String)
    case variable(id: UUID, key: String, profileID: UUID)

    var title: String {
        switch self {
        case .profile: return "删除配置？"
        case .variable: return "删除变量？"
        }
    }

    var buttonTitle: String {
        switch self {
        case .profile(_, let name): return "删除“\(name)”"
        case .variable(_, let key, _): return "删除 \(key)"
        }
    }

    func message(activeProfileID: UUID?) -> String {
        switch self {
        case .profile(let id, _):
            return id == activeProfileID
                ? "该配置当前已启用。EnvBox 会先清理它写入的环境变量，再永久删除配置。"
                : "配置文件与变量将被永久删除。"
        case .variable(_, let key, let profileID):
            return profileID == activeProfileID
                ? "“\(key)”及其值将从配置中删除。如果此前已写入本机，也会一并撤回。"
                : "“\(key)”及其值将从此配置中删除，不影响当前环境。"
        }
    }

    @MainActor func confirm(in model: AppModel) {
        switch self {
        case .profile(let id, _): Task { await model.deleteProfile(id) }
        case .variable(let id, _, let profileID): model.deleteVariable(id, profileID: profileID)
        }
    }
}
