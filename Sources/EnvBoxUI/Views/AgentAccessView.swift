import EnvBoxCore
import SwiftUI

struct AgentAccessView: View {
    private let installer = AgentSkillInstaller()
    @State private var target: AgentSkillTarget? = .claude
    @State private var isWorking = false

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            VStack(alignment: .leading, spacing: 4) {
                Text("Agent 接入").font(.title2.bold())
                Text("本地内置技能 · 当前 macOS 用户").foregroundStyle(.secondary)
            }
            Picker("Agent", selection: $target) {
                ForEach(AgentSkillTarget.allCases, id: \.self) { agent in
                    Text(agent.rawValue).tag(Optional(agent))
                }
                Text("其他 Agent").tag(AgentSkillTarget?.none)
            }
            .pickerStyle(.segmented)
            .disabled(isWorking)

            VStack(alignment: .leading, spacing: 8) {
                path("内置 CLI", installer.cliURL.path)
                path("内置 Skill", installer.skillURL.path)
                if let target {
                    path("安装到", installer.destination(for: target).path)
                    Text("使用此 Agent 的默认用户目录，不读取环境覆盖或项目配置。")
                        .font(.caption).foregroundStyle(.secondary)
                } else {
                    Text("目的地：由 Agent 确认其用户级 skills 目录，不写入项目。")
                        .font(.callout).foregroundStyle(.secondary)
                }
            }
            Divider()
            AgentInstallControls(installer: installer, target: target, isWorking: $isWorking)
                .id(target)
        }
    }

    private func path(_ label: String, _ path: String) -> some View {
        LabeledContent {
            Text(verbatim: path)
                .font(.callout.monospaced()).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
        } label: {
            Text(label).foregroundStyle(.secondary).frame(width: 64, alignment: .leading)
        }
    }
}

private struct AgentInstallControls: View {
    let installer: AgentSkillInstaller
    let target: AgentSkillTarget?
    @Binding var isWorking: Bool

    private enum Status: Sendable {
        case checking
        case target(AgentSkillReport)
        case readyToCopy(String)
        case unavailable(String)
    }

    @State private var status: Status = .checking
    @State private var copyFeedback: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                switch status {
                case .checking:
                    ProgressView().controlSize(.small)
                    Text("正在检查…")
                case .target(let report):
                    switch report.state {
                    case .absent: Label("未安装", systemImage: "circle.dashed")
                    case .installed: Label("已安装", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
                    case .conflict: Label("存在冲突", systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                    case .unavailable: unavailableLabel
                    }
                case .readyToCopy: Label("安装提示词已就绪", systemImage: "text.bubble")
                case .unavailable: unavailableLabel
                }
                Spacer()
                Button { run(install: false) } label: { Label("刷新状态", systemImage: "arrow.clockwise") }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).help("刷新状态")
                    .disabled(!ready || isWorking)
            }
            .font(.headline)
            Text(message).font(.callout).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let target {
                Button { run(install: !isInstalled) } label: {
                    Label(isInstalled ? "验证安装" : "安装到 \(target.rawValue)", systemImage: isInstalled ? "checkmark.circle" : "square.and.arrow.down")
                }
                .buttonStyle(.borderedProminent).disabled(!canInstall || isWorking)
            } else {
                Button { run(install: false, copy: true) } label: {
                    Label("复制给 Agent 的本地安装提示词", systemImage: "doc.on.doc")
                }
                .buttonStyle(.borderedProminent).disabled(!canCopy || isWorking)
            }
        }
        .task { await check(install: false) }
    }

    private var message: String {
        if let copyFeedback { return copyFeedback }
        switch status {
        case .checking: return "正在核对本机文件。"
        case .target(let report): return report.message
        case .readyToCopy: return "复制后粘贴给 Agent。验证仅需 CLI 版本，不需要读取凭据。"
        case .unavailable(let reason): return reason
        }
    }

    private var unavailableLabel: some View {
        Label("不可用", systemImage: "exclamationmark.circle").foregroundStyle(.orange)
    }

    private var ready: Bool { if case .checking = status { return false }; return true }
    private var canCopy: Bool { if case .readyToCopy = status { return true }; return false }
    private var isInstalled: Bool { if case .target(let r) = status { return r.state == .installed }; return false }
    private var canInstall: Bool {
        if case .target(let r) = status { return r.state == .absent || r.state == .installed }
        return false
    }

    private func run(install: Bool, copy: Bool = false) {
        guard !isWorking else { return }
        isWorking = true
        Task { @MainActor in
            defer { isWorking = false }
            await check(install: install)
            if copy, case .readyToCopy(let prompt) = status {
                let copied = ClipboardService.shared.copy(prompt, clearAfter: nil)
                copyFeedback = copied ? "已复制。请粘贴到目标 Agent 会话，核对用户级目录后安装。" : "复制失败，请检查剪贴板后重试。"
            }
        }
    }

    @MainActor private func check(install: Bool) async {
        status = .checking
        copyFeedback = nil
        let result: Status = await Task.detached(priority: .userInitiated) { [target, installer] in
            if let target {
                return .target(install ? installer.install(for: target) : installer.status(for: target))
            }
            do { return .readyToCopy(try installer.installationPrompt()) }
            catch { return .unavailable(error.localizedDescription) }
        }.value
        if !Task.isCancelled { status = result }
    }
}
