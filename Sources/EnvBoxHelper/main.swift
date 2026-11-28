import EnvBoxCore
import Foundation

@main
struct EnvBoxCLI {
    static func main() async {
        do {
            switch try CLICommand(Array(CommandLine.arguments.dropFirst())) {
            case .help(let topic):
                print(topic.map { $0.usage + "\n" + $0.detail } ?? CLITopic.overview)
            case .version: print(EnvBoxVersion.current)
            case .describe(let keys):
                let payload = try await VaultStore().load()
                let description: [String: Any]
                if payload.activeProfile == nil {
                    description = ["available": false, "generation": "", "vars": [], "count": 0, "missing": keys]
                } else {
                    description = try ActiveEnvironment(payload: payload).describe(keys: keys)
                }
                let data = try JSONSerialization.data(withJSONObject: description, options: [.prettyPrinted, .sortedKeys])
                try FileHandle.standardOutput.write(contentsOf: data + Data([0x0a]))
            case .exec(let request):
                let env = try ActiveEnvironment(payload: try await VaultStore().load())
                let result = try await env.execute(request)
                exit(result.timedOut ? 124 : result.exitCode)
            }
        } catch {
            FileHandle.standardError.write(Data((error.localizedDescription + "\n").utf8))
            exit(error is CLIUsageError ? 2 : 1)
        }
    }
}
