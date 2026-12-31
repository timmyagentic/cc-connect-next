import Foundation

@main struct InstallerStepTests {
    static func main() throws {
        func event(_ stage: String, _ reason: String? = nil, _ status: String = "ready") -> InstallEvent {
            InstallEvent(schema_version: 1, stage: stage, status: status, reason: reason,
                         target_version: "v0.5.0-beta.12", architecture: "arm64", runtime_path: nil,
                         existing_paths: nil, service_ready: false, reply_verified: false,
                         qr_image: nil, project: nil, bot_name: nil, chat_url: nil)
        }
        func check(_ expected: InstallerStep, _ e: InstallEvent?, runtime: Bool = false,
                   connected: Bool = false, reviewing: Bool = false) {
            let actual = InstallerStep.resolve(event: e, runtimeReady: runtime, connected: connected, reviewingPermissions: reviewing)
            precondition(actual == expected, "Expected \(expected), got \(actual) for \(e?.stage ?? "nil") / \(e?.reason ?? "nil")")
        }
        check(.preflight, nil)
        check(.preflight, event("inspect", "fresh_install"))
        check(.install, event("download", nil, "running"))
        check(.install, event("verify", "checksum_mismatch", "blocked"))
        check(.connect, event("installed", "runtime_verified"))
        check(.connect, event("inspect", "runtime_verified"))
        check(.connect, event("inspect", "runtime_verified"), runtime: true)
        check(.connect, event("connect", "lark_cli_required", "blocked"), runtime: true)
        check(.connect, event("connect", "scan_qr", "user_action_required"), runtime: true)
        check(.preflight, event("inspect", "existing_runtime_needs_review"), runtime: true)
        check(.getStarted, event("connected", "bot_verified_online"), runtime: true, connected: true)
        check(.permissions, event("connected", "bot_verified_online"), runtime: true, connected: true, reviewing: true)
        check(.permissions, event("permissions", "permission_setup_deferred", "blocked"), runtime: true, connected: true)
        check(.getStarted, event("permissions", "permission_review_completed"), runtime: true, connected: true)
        print("14 installer progress cases passed")
    }
}
