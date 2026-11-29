import Darwin
import Foundation
import XCTest
@testable import EnvBoxCore

final class AgentSkillInstallerTests: XCTestCase {
    private let fm = FileManager.default

    private struct Fixture {
        let root: URL
        let home: URL
        let bundle: URL
        let installer: AgentSkillInstaller
        let skill = Data("---\nname: envbox\n---\n内置技能。\n".utf8)
        var pointer: Data { Data((installer.cliURL.path + "\n").utf8) }
    }

    private func fixture() throws -> Fixture {
        let temporary = try makeTemporaryDirectory()
        addTeardownBlock { try FileManager.default.removeItem(at: temporary) }
        // /var is a symlink on macOS; pass the physical fixture root, never resolve links in installer inputs.
        let path = try XCTUnwrap(realpath(temporary.path, nil))
        defer { free(path) }
        let root = URL(fileURLWithPath: String(cString: path), isDirectory: true)
        let home = root.appendingPathComponent("Test Home", isDirectory: true)
        let bundle = root.appendingPathComponent("Local （测试） EnvBox.app", isDirectory: true)
        let installer = AgentSkillInstaller(bundleURL: bundle, home: home)
        let f = Fixture(root: root, home: home, bundle: bundle, installer: installer)
        for dir in [home, installer.cliURL.deletingLastPathComponent(), installer.skillURL.deletingLastPathComponent()] {
            try makeDirectory(dir)
        }
        // Executable but not a runnable binary: installing or checking must never execute it.
        try Data("CLI fixture".utf8).write(to: installer.cliURL)
        try fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: installer.cliURL.path)
        try f.skill.write(to: installer.skillURL)
        return f
    }

    private func makeDirectory(_ url: URL) throws {
        try fm.createDirectory(at: url, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }

    private func entries(_ dir: URL) throws -> [String] { try fm.contentsOfDirectory(atPath: dir.path).sorted() }

    private func info(_ url: URL) throws -> stat {
        var info = stat()
        guard lstat(url.path, &info) == 0 else { throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno)) }
        return info
    }

    func testThreeDefaultDestinationsAndReadOnlyStatus() throws {
        let f = try fixture()
        let defaults: [(AgentSkillTarget, String)] = [(.claude, ".claude"), (.codex, ".agents"), (.cursor, ".cursor")]
        for (agent, dir) in defaults {
            XCTAssertEqual(f.installer.destination(for: agent).path, f.home.path + "/\(dir)/skills/envbox")
            XCTAssertEqual(f.installer.status(for: agent).state, .absent)
        }
        XCTAssertEqual(try entries(f.home), [])
    }

    func testInstallAndRepeatPreserveBothFiles() throws {
        let f = try fixture()
        for agent in AgentSkillTarget.allCases {
            XCTAssertEqual(f.installer.install(for: agent).state, .installed)
            let dir = f.installer.destination(for: agent)
            let files = [("SKILL.md", f.skill), ("CLI_PATH.txt", f.pointer)]
            for (name, expected) in files {
                XCTAssertEqual(try Data(contentsOf: dir.appendingPathComponent(name)), expected)
            }
            let before = try files.map { try info(dir.appendingPathComponent($0.0)) }
            XCTAssertEqual(f.installer.install(for: agent).state, .installed)
            XCTAssertEqual(f.installer.status(for: agent).state, .installed)
            for (index, file) in files.enumerated() {
                let after = try info(dir.appendingPathComponent(file.0))
                XCTAssertEqual(before[index].st_ino, after.st_ino)
                XCTAssertEqual(before[index].st_mtimespec.tv_sec, after.st_mtimespec.tv_sec)
                XCTAssertEqual(before[index].st_mtimespec.tv_nsec, after.st_mtimespec.tv_nsec)
            }
            XCTAssertEqual(try entries(dir), ["CLI_PATH.txt", "SKILL.md"])
            XCTAssertEqual(try entries(dir.deletingLastPathComponent()), ["envbox"])
        }
    }

    func testExistingDirectoryIsNeverAdoptedRepairedOrOverwritten() throws {
        let f = try fixture()
        let dir = f.installer.destination(for: .claude)
        try makeDirectory(dir)
        XCTAssertEqual(f.installer.install(for: .claude).state, .conflict)
        XCTAssertEqual(try entries(dir), [])
        let skill = dir.appendingPathComponent("SKILL.md"), pointer = dir.appendingPathComponent("CLI_PATH.txt")
        try f.skill.write(to: skill)
        XCTAssertEqual(f.installer.install(for: .claude).state, .conflict)
        XCTAssertEqual(try entries(dir), ["SKILL.md"])
        try Data("/old installation/envbox\n".utf8).write(to: pointer)
        XCTAssertEqual(f.installer.install(for: .claude).state, .conflict)
        XCTAssertEqual(try String(contentsOf: pointer), "/old installation/envbox\n")
        try Data("custom skill".utf8).write(to: skill)
        try f.pointer.write(to: pointer)
        XCTAssertEqual(f.installer.status(for: .claude).state, .conflict)
        XCTAssertEqual(f.installer.install(for: .claude).state, .conflict)
        XCTAssertEqual(try String(contentsOf: skill), "custom skill")
        XCTAssertEqual(try entries(dir.deletingLastPathComponent()), ["envbox"])
    }

    func testMissingOrNonExecutableBundleInputsLeaveHomeUnchanged() throws {
        for issue in ["missingCli", "missingSkill", "nonExecutableCli", "emptySkill"] {
            let f = try fixture()
            switch issue {
            case "missingCli": try fm.removeItem(at: f.installer.cliURL)
            case "missingSkill": try fm.removeItem(at: f.installer.skillURL)
            case "nonExecutableCli": try fm.setAttributes([.posixPermissions: 0o600], ofItemAtPath: f.installer.cliURL.path)
            default: try Data().write(to: f.installer.skillURL)
            }
            XCTAssertEqual(f.installer.status(for: .cursor).state, .unavailable, issue)
            XCTAssertEqual(f.installer.install(for: .cursor).state, .unavailable, issue)
            XCTAssertThrowsError(try f.installer.installationPrompt(), issue)
            XCTAssertEqual(try entries(f.home), [], issue)
        }
    }

    func testExtraOwnedFilesArePreservedAsConflict() throws {
        let f = try fixture(), dir = f.installer.destination(for: .codex)
        XCTAssertEqual(f.installer.install(for: .codex).state, .installed)
        let notes = dir.appendingPathComponent("notes.md")
        try Data("my notes".utf8).write(to: notes)
        XCTAssertEqual(f.installer.install(for: .codex).state, .conflict)
        XCTAssertEqual(try String(contentsOf: notes), "my notes")
    }

    func testRefusesLinksAtEveryDestinationComponent() throws {
        let names = [".agents", "skills", "envbox", "SKILL.md", "CLI_PATH.txt"]
        for name in names {
            let f = try fixture()
            let dir = f.installer.destination(for: .codex)
            let external = f.root.appendingPathComponent("external", isDirectory: true)
            try makeDirectory(external)
            let link: URL, destination: URL
            switch name {
            case ".agents", "skills", "envbox":
                let idx = try XCTUnwrap(names.firstIndex(of: name))
                link = names.prefix(idx + 1).reduce(f.home) { $0.appendingPathComponent($1, isDirectory: true) }
                destination = external
            default:
                link = dir.appendingPathComponent(name)
                destination = external.appendingPathComponent("private")
                try (name == "SKILL.md" ? f.skill : f.pointer).write(to: destination)
                try makeDirectory(dir)
                if name == "CLI_PATH.txt" { try f.skill.write(to: dir.appendingPathComponent("SKILL.md")) }
            }
            try makeDirectory(link.deletingLastPathComponent())
            try fm.createSymbolicLink(at: link, withDestinationURL: destination)
            let before = try entries(external)
            XCTAssertEqual(f.installer.status(for: .codex).state, .conflict, name)
            XCTAssertEqual(f.installer.install(for: .codex).state, .conflict, name)
            XCTAssertEqual(try entries(external), before, name)
            XCTAssertEqual(try fm.destinationOfSymbolicLink(atPath: link.path), destination.path, name)
        }
    }

    func testRefusesHardLinksSpecialFilesAndLinkedBundleSource() throws {
        let f = try fixture()
        let dir = f.installer.destination(for: .cursor)
        try makeDirectory(dir)
        let skill = dir.appendingPathComponent("SKILL.md")
        try f.pointer.write(to: dir.appendingPathComponent("CLI_PATH.txt"))
        let external = f.root.appendingPathComponent("custom-file")
        try f.skill.write(to: external)
        XCTAssertEqual(link(external.path, skill.path), 0)
        XCTAssertEqual(f.installer.install(for: .cursor).state, .conflict)
        try fm.removeItem(at: skill)
        XCTAssertEqual(mkfifo(skill.path, 0o600), 0)
        XCTAssertEqual(f.installer.install(for: .cursor).state, .conflict)
        try fm.removeItem(at: f.installer.skillURL)
        try fm.createSymbolicLink(at: f.installer.skillURL, withDestinationURL: external)
        XCTAssertEqual(f.installer.install(for: .claude).state, .unavailable)
        XCTAssertEqual(try entries(f.home), [".cursor"])
    }

    func testAbsentIsOnlyReportedForAWritableDestination() throws {
        try XCTSkipIf(geteuid() == 0, "root bypasses directory write permissions")
        let f = try fixture()
        let parent = f.home.appendingPathComponent(".agents")
        try makeDirectory(parent)
        try fm.setAttributes([.posixPermissions: 0o500], ofItemAtPath: parent.path)
        defer { try? fm.setAttributes([.posixPermissions: 0o700], ofItemAtPath: parent.path) }
        XCTAssertEqual(f.installer.status(for: .codex).state, .unavailable)
        XCTAssertEqual(f.installer.install(for: .codex).state, .unavailable)
        XCTAssertEqual(try entries(parent), [])
    }

    func testSelectedTargetDoesNotReadSiblingAgentsOtherSkillsOrCredentials() throws {
        let f = try fixture()
        let otherDirs = [".claude", ".cursor", ".agents/skills/another-skill"].map { f.home.appendingPathComponent($0) }
        for dir in otherDirs { try makeDirectory(dir) }
        let decoys = otherDirs.map { $0.appendingPathComponent("SKILL.md") } + [f.home.appendingPathComponent(".zshrc")]
        for file in decoys { try Data("must stay unread".utf8).write(to: file) }
        let sentinels = otherDirs + decoys
        let old = timeval(tv_sec: 946_684_800, tv_usec: 0)
        for url in sentinels {
            XCTAssertEqual([old, old].withUnsafeBufferPointer { utimes(url.path, $0.baseAddress) }, 0)
        }
        XCTAssertEqual(f.installer.status(for: .codex).state, .absent)
        XCTAssertEqual(f.installer.install(for: .codex).state, .installed)
        XCTAssertEqual(f.installer.status(for: .codex).state, .installed)
        _ = try f.installer.installationPrompt()
        for url in sentinels { XCTAssertEqual(try info(url).st_atimespec.tv_sec, old.tv_sec, url.lastPathComponent) }
    }

    func testOtherAgentPromptDoesNotRequireAHomeOrGlobalCLI() throws {
        let f = try fixture()
        let missing = f.root.appendingPathComponent("nonexistent-home")
        let installer = AgentSkillInstaller(bundleURL: f.bundle, home: missing)
        let prompt = try installer.installationPrompt()
        for required in [f.installer.cliURL.path, f.installer.skillURL.path, "用户级", "不覆盖", "绝对路径", "CLI_PATH.txt", "version", "不读取凭据", "不修改 PATH"] {
            XCTAssertTrue(prompt.contains(required), required)
        }
        XCTAssertFalse(fm.fileExists(atPath: missing.path))
    }

    func testConcurrentInstallersPublishOnlyOneCompleteDirectory() async throws {
        let f = try fixture(), agent = AgentSkillTarget.codex
        let installer = f.installer
        await withTaskGroup(of: AgentSkillState.self) { group in
            for _ in 0..<8 { group.addTask { installer.install(for: agent).state } }
            for await state in group { XCTAssertEqual(state, .installed) }
        }
        let dir = installer.destination(for: agent)
        XCTAssertEqual(try entries(dir.deletingLastPathComponent()), ["envbox"])
        XCTAssertEqual(try entries(dir), ["CLI_PATH.txt", "SKILL.md"])
        XCTAssertEqual(try Data(contentsOf: dir.appendingPathComponent("SKILL.md")), f.skill)
        XCTAssertEqual(try Data(contentsOf: dir.appendingPathComponent("CLI_PATH.txt")), f.pointer)
    }
}
