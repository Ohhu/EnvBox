import EnvBoxCore
import SwiftUI

@MainActor
public struct EnvBoxMainScene: Scene {
    @State private var model: AppModel

    public init() {
        let model = AppModel.shared
        _model = State(initialValue: model)
        EnvBoxApplicationDelegate.attach(model: model)
    }

    public var body: some Scene {
        Window("EnvBox", id: "main") {
            RootView()
                .environment(model)
        }
        .defaultSize(width: 1180, height: 760)
        .windowToolbarStyle(.unified)
        .windowResizability(.contentMinSize)
        .commands {
            EnvBoxCommands()
        }

        MenuBarExtra {
            MenuBarQuickSwitchView()
                .environment(model)
                .task { await model.bootstrap() }
        } label: {
            Image(systemName: model.activeProfile == nil ? "shippingbox" : "shippingbox.fill")
                .accessibilityLabel("EnvBox")
        }
        .menuBarExtraStyle(.window)

        Settings {
            SettingsView()
                .environment(model)
        }
    }
}

private struct EnvBoxCommands: Commands {
    @FocusedValue(\.envBoxMainModel) private var model

    var body: some Commands {
        CommandGroup(replacing: .newItem) {
            MainCommandButton(command: .newProfile, model: model)
                .keyboardShortcut("n")
            Divider()
            MainCommandButton(command: .importProfiles, model: model)
                .keyboardShortcut("o")
            MainCommandButton(command: .exportAll, model: model)
                .keyboardShortcut("e", modifiers: [.command, .shift])
        }
        CommandGroup(after: .textEditing) {
            MainCommandButton(command: .search, model: model)
                .keyboardShortcut("f")
        }
        CommandMenu("环境") {
            MainCommandButton(command: .refresh, model: model)
                .keyboardShortcut("r")
            MainCommandButton(command: .applySelected, model: model)
                .keyboardShortcut(.return, modifiers: .command)
            MainCommandButton(command: .deactivate, model: model)
            Divider()
            MainCommandButton(command: .hideSensitive, model: model)
        }
        CommandGroup(after: .help) {
            Button("EnvBox GitHub") { AppModel.shared.openGitHub() }
        }
    }
}
