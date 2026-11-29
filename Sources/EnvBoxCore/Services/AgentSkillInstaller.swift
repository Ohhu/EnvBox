import Darwin
import Foundation

public enum AgentSkillTarget: String, CaseIterable, Sendable {
    case claude = "Claude Code"
    case codex = "Codex"
    case cursor = "Cursor"

    fileprivate var homeComponent: String {
        switch self {
        case .claude: return ".claude"
        case .codex: return ".agents"
        case .cursor: return ".cursor"
        }
    }
}

public enum AgentSkillState: String, Sendable { case absent, installed, conflict, unavailable }

public struct AgentSkillReport: Sendable {
    public let state: AgentSkillState
    public let message: String
}

/// Only the explicitly selected agent's default user directory and the two packaged resources are in scope.
/// There is no discovery of installed agents, configuration, shell, vault, PATH or other skills.
public struct AgentSkillInstaller: Sendable {
    public let cliURL: URL
    public let skillURL: URL
    private let home: URL
    private static let skill = "SKILL.md"
    private static let pointer = "CLI_PATH.txt"
    private static let maxSkillBytes = 1_048_576

    public init(bundleURL: URL = Bundle.main.bundleURL, home: URL = FileManager.default.homeDirectoryForCurrentUser) {
        self.home = home
        cliURL = bundleURL.appendingPathComponent("Contents/Helpers/envbox", isDirectory: false)
        skillURL = bundleURL.appendingPathComponent("Contents/Resources/skills/envbox/SKILL.md", isDirectory: false)
    }

    public func destination(for target: AgentSkillTarget) -> URL {
        home.appendingPathComponent(target.homeComponent, isDirectory: true)
            .appendingPathComponent("skills/envbox", isDirectory: true)
    }

    public func status(for target: AgentSkillTarget) -> AgentSkillReport { process(target, install: false) }
    public func install(for target: AgentSkillTarget) -> AgentSkillReport { process(target, install: true) }

    /// Copying is a separate, read-only flow. Paths are data, not a shell snippet to evaluate.
    public func installationPrompt() throws -> String {
        _ = try bundledSkill()
        return """
        请从本机的 EnvBox 应用包安装 EnvBox Skill，仅限此 Agent 的当前用户范围。请先确认该 Agent 官方的用户级 skills 目录；不明确则询问我，不猜测，不写工作区或系统目录。

        CLI 绝对路径：
        \(cliURL.path)
        内置 SKILL.md 绝对路径：
        \(skillURL.path)

        将上面的路径当作字面量，不作 shell 展开。仅安装到该用户级 skills 目录下的 envbox 子目录：原样复制内置 SKILL.md，并在同目录新建 CLI_PATH.txt（UTF-8 单行，内容为上述 CLI 绝对路径，末尾换行）。仅在新目录中原子安装两份文件；如已完全一致则跳过。不覆盖、不删除、不合并已有内容；遇到符号链接、特殊文件、冲突或权限不足则停止并告诉我。
        验证时只用上述绝对路径运行 CLI 的 version 子命令，不读取凭据、钥匙串、环境变量或配置库，也不执行 describe 或 exec。不联网，不扫描其他目录，不修改 PATH、shell 启动文件或 Agent 配置文件。请报告实际目录、安装结果及是否需要重开 Agent 会话。
        """
    }

    private func bundledSkill() throws -> Data {
        do {
            let helpers = try Directory(absolute: cliURL.deletingLastPathComponent())
            let file = try helpers.entry(cliURL.lastPathComponent)
            guard file.isSingleRegular, file.st_size > 0,
                  faccessat(helpers.fd, cliURL.lastPathComponent, X_OK, AT_EACCESS | AT_SYMLINK_NOFOLLOW) == 0
            else { throw FileIssue.unsafe }
        } catch { throw BundleIssue.cli }
        do {
            let source = try Directory(absolute: skillURL.deletingLastPathComponent())
            let bytes = try source.readRegular(Self.skill, limit: Self.maxSkillBytes, userOwned: false)
            guard !bytes.isEmpty else { throw FileIssue.unsafe }
            return bytes
        } catch { throw BundleIssue.skill }
    }

    private func process(_ target: AgentSkillTarget, install: Bool) -> AgentSkillReport {
        let bytes: Data
        do { bytes = try bundledSkill() } catch { return .init(state: .unavailable, message: error.localizedDescription) }
        let pointer = Data((cliURL.path + "\n").utf8)
        var created: [(parent: Directory, name: String, child: Directory)] = []
        // Roll back *empty* parents created by this attempt; never recursively delete a path.
        defer { for item in created.reversed() { item.parent.removeEmpty(item.name, ifSameAs: item.child) } }
        do {
            var parent = try Directory(absolute: home)
            try parent.checkUserDirectory()
            for component in [target.homeComponent, "skills"] {
                do { parent = try parent.child(component) } catch FileIssue.posix(ENOENT) {
                    try parent.checkWritable()
                    guard install else { return Self.absent }
                    let result = try parent.makeChild(component, exclusive: false)
                    if result.created { created.append((parent, component, result.directory)) }
                    parent = result.directory
                }
                try parent.checkUserDirectory()
            }
            if let existing = try existing(in: parent, bytes: bytes, pointer: pointer) { return existing }
            try parent.checkWritable()
            guard install else { return Self.absent }

            // Stage on the same volume and publish with RENAME_EXCL, even if another installer races us.
            let name = ".envbox-install-" + UUID().uuidString
            let stage = try parent.makeChild(name, exclusive: true).directory
            var published = false
            defer {
                if !published {
                    _ = unlinkat(stage.fd, Self.skill, 0)
                    _ = unlinkat(stage.fd, Self.pointer, 0)
                    parent.removeEmpty(name, ifSameAs: stage)
                }
            }
            try stage.create(Self.skill, data: bytes)
            try stage.create(Self.pointer, data: pointer)
            guard renameatx_np(parent.fd, name, parent.fd, "envbox", UInt32(RENAME_EXCL)) == 0 else {
                let code = errno
                if code == EEXIST, let result = try existing(in: parent, bytes: bytes, pointer: pointer) { return result }
                throw FileIssue.posix(code)
            }
            published = true
            created.removeAll()
            return .init(state: .installed, message: "已安装。请在 \(target.rawValue) 中新开会话，使用 envbox 技能。")
        } catch FileIssue.unsafe {
            return Self.conflict
        } catch FileIssue.posix(let code) where code == ELOOP || code == ENOTDIR {
            return Self.conflict
        } catch {
            return .init(state: .unavailable, message: "无法在此用户目录安全安装。请检查目录权限、可用空间和文件系统支持，再刷新状态。")
        }
    }

    private func existing(in parent: Directory, bytes: Data, pointer: Data) throws -> AgentSkillReport? {
        let dir: Directory
        do { dir = try parent.child("envbox") } catch FileIssue.posix(ENOENT) { return nil }
        try dir.checkUserDirectory()
        do {
            guard try dir.containsOnly([Self.skill, Self.pointer]),
                  try dir.readRegular(Self.skill, limit: bytes.count, userOwned: true) == bytes,
                  try dir.readRegular(Self.pointer, limit: pointer.count, userOwned: true) == pointer
            else { return Self.conflict }
        } catch FileIssue.posix(ENOENT) { return Self.conflict }
        return .init(state: .installed, message: "两份本地文件均与当前应用一致，无需更改。可新开 Agent 会话使用。")
    }

    private static let absent = AgentSkillReport(state: .absent, message: "尚未安装。安装将只在下方用户目录中创建两份文件。")
    private static let conflict = AgentSkillReport(state: .conflict, message: "目录不安全、已自定义或安装不完整。未覆盖现有内容；请先自行核对目的地，再刷新状态。")
}

private enum BundleIssue: LocalizedError {
    case cli, skill
    var errorDescription: String? {
        switch self {
        case .cli: return "应用包中的 CLI 缺失、不可执行或路径不安全。请从完整的 EnvBox.app 重试。"
        case .skill: return "应用包中的 SKILL.md 缺失、无法读取或不安全。请从完整的 EnvBox.app 重试。"
        }
    }
}

private enum FileIssue: Error { case posix(Int32), unsafe }

private extension stat {
    var isSingleRegular: Bool { st_mode & S_IFMT == S_IFREG && st_nlink == 1 }
    var isPrivateToUser: Bool { st_uid == geteuid() && st_mode & 0o022 == 0 }
    func sameFile(as other: stat) -> Bool { st_dev == other.st_dev && st_ino == other.st_ino }
}

/// Pin directory handles as we walk, and never follow a symlink, including in bundle/home ancestors.
private final class Directory {
    let fd: Int32

    init(absolute url: URL) throws {
        guard url.isFileURL, url.path.hasPrefix("/"), !url.pathComponents.contains(".."),
              url.path.rangeOfCharacter(from: .controlCharacters) == nil else { throw FileIssue.unsafe }
        fd = open(url.path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW_ANY | O_CLOEXEC)
        guard fd >= 0 else { throw FileIssue.posix(errno) }
    }

    private init(child name: String, parent: Directory) throws {
        fd = openat(parent.fd, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
        guard fd >= 0 else { throw FileIssue.posix(errno) }
    }

    deinit { _ = close(fd) }
    func child(_ name: String) throws -> Directory { try Directory(child: name, parent: self) }

    func makeChild(_ name: String, exclusive: Bool) throws -> (directory: Directory, created: Bool) {
        guard mkdirat(fd, name, 0o700) == 0 else {
            let code = errno
            guard !exclusive, code == EEXIST else { throw FileIssue.posix(code) }
            return (try child(name), false)
        }
        let created = try entry(name)
        do {
            let directory = try child(name)
            var opened = stat()
            guard fstat(directory.fd, &opened) == 0, created.sameFile(as: opened) else { throw FileIssue.unsafe }
            return (directory, true)
        } catch {
            // Even a failed open (for example EMFILE) must not strand a directory we just created.
            removeEmpty(name, original: created)
            throw error
        }
    }

    func entry(_ name: String) throws -> stat {
        var info = stat()
        guard fstatat(fd, name, &info, AT_SYMLINK_NOFOLLOW) == 0 else { throw FileIssue.posix(errno) }
        return info
    }

    // Don't report a user-managed directory (extra scripts, etc.) as the bundled skill.
    func containsOnly(_ expected: Set<String>) throws -> Bool {
        let copy = dup(fd)
        guard copy >= 0 else { throw FileIssue.posix(errno) }
        guard let stream = fdopendir(copy) else {
            let code = errno; _ = close(copy); throw FileIssue.posix(code)
        }
        defer { closedir(stream) }
        var remaining = expected
        while true {
            errno = 0
            guard let entry = readdir(stream) else {
                if errno != 0 { throw FileIssue.posix(errno) }
                return remaining.isEmpty
            }
            let name = withUnsafeBytes(of: &entry.pointee.d_name) {
                String(decoding: $0.prefix { $0 != 0 }, as: UTF8.self)
            }
            if name != ".", name != "..", remaining.remove(name) == nil { return false }
        }
    }

    func checkUserDirectory() throws {
        var info = stat()
        guard fstat(fd, &info) == 0 else { throw FileIssue.posix(errno) }
        guard info.isPrivateToUser else { throw FileIssue.unsafe }
    }

    func checkWritable() throws {
        guard faccessat(fd, ".", W_OK | X_OK, AT_EACCESS) == 0 else { throw FileIssue.posix(errno) }
        let info = try entry(".")
        guard info.st_flags & UInt32(UF_IMMUTABLE | SF_IMMUTABLE | UF_APPEND | SF_APPEND) == 0
        else { throw FileIssue.posix(EPERM) }
    }

    func readRegular(_ name: String, limit: Int, userOwned: Bool) throws -> Data {
        let before = try entry(name)
        guard before.isSingleRegular, !userOwned || before.isPrivateToUser,
              before.st_size >= 0, before.st_size <= limit else { throw FileIssue.unsafe }
        let file = openat(fd, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard file >= 0 else { throw FileIssue.posix(errno) }
        let handle = FileHandle(fileDescriptor: file, closeOnDealloc: true)
        var after = stat()
        guard fstat(file, &after) == 0, before.sameFile(as: after), after.isSingleRegular,
              !userOwned || after.isPrivateToUser else { throw FileIssue.unsafe }
        var data = Data()
        while data.count <= limit {
            let chunk = try handle.read(upToCount: min(64 * 1024, limit + 1 - data.count)) ?? Data()
            if chunk.isEmpty { return data }
            data.append(chunk)
        }
        throw FileIssue.unsafe
    }

    func create(_ name: String, data: Data) throws {
        let file = openat(fd, name, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_CLOEXEC, 0o600)
        guard file >= 0 else { throw FileIssue.posix(errno) }
        let handle = FileHandle(fileDescriptor: file, closeOnDealloc: true)
        try handle.write(contentsOf: data)
        try handle.synchronize()
        try handle.close()
    }

    func removeEmpty(_ name: String, ifSameAs child: Directory) {
        var info = stat()
        guard fstat(child.fd, &info) == 0 else { return }
        removeEmpty(name, original: info)
    }

    private func removeEmpty(_ name: String, original: stat) {
        guard (try? entry(name))?.sameFile(as: original) == true else { return }
        _ = unlinkat(fd, name, AT_REMOVEDIR)
    }
}
