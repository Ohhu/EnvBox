import AppKit
import Foundation

@MainActor
final class ClipboardService {
    static let shared = ClipboardService()

    private var clearTask: Task<Void, Never>?

    private init() {}

    @discardableResult
    func copy(_ value: String, clearAfter seconds: TimeInterval?, concealed: Bool = false) -> Bool {
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        guard pasteboard.setString(value, forType: .string) else { return false }
        if concealed {
            // Well-behaved clipboard managers skip the ConcealedType marker instead of persisting secrets.
            pasteboard.setData(
                Data(),
                forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType")
            )
        }
        let changeCount = pasteboard.changeCount

        clearTask?.cancel()
        guard let seconds else { return true }

        clearTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: UInt64(seconds * 1_000_000_000))
            guard !Task.isCancelled else { return }
            let current = NSPasteboard.general
            if current.changeCount == changeCount {
                current.clearContents()
            }
            self?.clearTask = nil
        }
        return true
    }

}
