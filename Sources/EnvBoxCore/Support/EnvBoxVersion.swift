import Foundation

public enum EnvBoxVersion {
    public static var current: String {
        let key = "CFBundleShortVersionString"
        if let version = Bundle.main.object(forInfoDictionaryKey: key) as? String { return version }
        // The installed CLI is a standalone executable at Contents/Helpers/envbox.
        if let helpers = Bundle.main.executableURL?.resolvingSymlinksInPath().deletingLastPathComponent(),
           helpers.lastPathComponent == "Helpers" {
            let app = helpers.deletingLastPathComponent().deletingLastPathComponent()
            if let version = Bundle(url: app)?.object(forInfoDictionaryKey: key) as? String { return version }
        }
        return "development"
    }
}
