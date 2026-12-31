// Progress follows the visible onboarding screen, not merely the helper's
// last operation. Inspect can return a verified runtime after installation.
enum InstallerStep: Int {
    case preflight, install, connect, permissions, getStarted

    static func resolve(event: InstallEvent?, runtimeReady: Bool, connected: Bool, reviewingPermissions: Bool = false) -> Self {
        if connected {
            if reviewingPermissions || (event?.stage == "permissions" && event?.reason != "permission_review_completed") {
                return .permissions
            }
            return .getStarted
        }
        if ["existing_installation", "existing_runtime_needs_review", "existing_service_needs_review"].contains(event?.reason ?? "") {
            return .preflight
        }
        if runtimeReady || event?.reason == "runtime_verified" {
            return .connect
        }
        switch event?.stage {
        case "download", "verify", "install": return .install
        case "installed", "dependencies", "connect": return .connect
        default: return .preflight
        }
    }
}
