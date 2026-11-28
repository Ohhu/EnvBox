import Darwin
import Foundation

public struct GroupProcessResult: Sendable {
    public let exitCode: Int32
    public let timedOut: Bool
}

/// A CLI child inherits the caller's output handles (including terminals and redirects).
public enum GroupProcessRunner {
    public static func run(
        executable: URL, arguments: [String], environment: [String: String], input: Data?,
        timeout: TimeInterval, stdout: FileHandle = .standardOutput, stderr: FileHandle = .standardError
    ) async throws -> GroupProcessResult {
        try await withCheckedThrowingContinuation { continuation in
            DispatchQueue.global(qos: .userInitiated).async {
                continuation.resume(with: Result {
                    try runBlocking(executable, arguments, environment, input, timeout, stdout, stderr)
                })
            }
        }
    }

    private static func runBlocking(
        _ executable: URL, _ arguments: [String], _ environment: [String: String], _ input: Data?,
        _ timeout: TimeInterval, _ stdout: FileHandle, _ stderr: FileHandle
    ) throws -> GroupProcessResult {
        let process = Process()
        process.executableURL = executable
        process.arguments = arguments
        process.environment = environment
        process.standardOutput = stdout
        process.standardError = stderr
        let pipe = input == nil ? nil : Pipe()
        var writer = pipe?.fileHandleForWriting
        if let pipe {
            let fd = pipe.fileHandleForWriting.fileDescriptor
            let flags = fcntl(fd, F_GETFL)
            guard flags != -1, fcntl(fd, F_SETFL, flags | O_NONBLOCK) != -1,
                  fcntl(fd, F_SETNOSIGPIPE, 1) != -1 else {
                throw EnvBoxError.processFailed("无法创建输入管道")
            }
            process.standardInput = pipe
        } else {
            process.standardInput = FileHandle.standardInput
        }
        do { try process.run() } catch {
            throw EnvBoxError.processFailed("无法启动 \(executable.lastPathComponent)")
        }

        let pid = process.processIdentifier
        let hasOwnGroup = getpgid(pid) == pid || setpgid(pid, pid) == 0
        let deadline = DispatchTime.now() + timeout
        var timedOut = false
        var sent = 0
        func closeInput() {
            try? writer?.close()
            writer = nil
        }
        defer { closeInput() }
        // Nonblocking writes share the deadline; a child or descendant that leaves
        // stdin unread cannot strand a writer. Closing the pipe also sends empty values.
        while process.isRunning {
            if let input, let fd = writer?.fileDescriptor {
                if sent < input.count {
                    let n = input.withUnsafeBytes { (bytes: UnsafeRawBufferPointer) in
                        Darwin.write(fd, bytes.baseAddress!.advanced(by: sent), input.count - sent)
                    }
                    if n > 0 { sent += n }
                    else if n < 0 && errno != EAGAIN && errno != EINTR { closeInput() }
                }
                if sent == input.count { closeInput() }
            }
            if DispatchTime.now() >= deadline {
                timedOut = true
                terminateTree(pid: pid, hasOwnGroup: hasOwnGroup)
                break
            }
            usleep(10_000)
        }
        process.waitUntilExit()
        let status = process.terminationStatus
        let code = process.terminationReason == .uncaughtSignal ? 128 + status : status
        if let input, sent != input.count && code == 0 && !timedOut {
            throw EnvBoxError.processFailed("未能将完整输入写入目标程序")
        }
        return GroupProcessResult(exitCode: code, timedOut: timedOut)
    }

    private static func terminateTree(pid: pid_t, hasOwnGroup: Bool) {
        if hasOwnGroup {
            kill(-pid, SIGTERM)
            usleep(200_000)
            kill(-pid, SIGKILL)
        }
        killTree(pid: pid, depth: 0)
    }

    private static func killTree(pid: pid_t, depth: Int) {
        guard depth < 8, pid > 0 else { return }
        var children = [pid_t](repeating: 0, count: 256)
        let byteCount = Int32(children.count * MemoryLayout<pid_t>.size)
        let listed = proc_listchildpids(pid, &children, byteCount)
        if listed > 0 {
            for child in children.prefix(min(Int(listed), children.count)) where child > 0 {
                killTree(pid: child, depth: depth + 1)
            }
        }
        kill(pid, SIGKILL)
    }
}
