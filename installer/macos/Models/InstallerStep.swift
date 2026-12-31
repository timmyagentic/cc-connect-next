// Presentation-only progression. The helper remains the source of truth for
// verified runtime ownership, connection, and permission review completion.
enum InstallerStep: Int {
    case preflight, install, connect, permissions, getStarted

    static func resolve(event: InstallEvent?, runtimeReady: Bool, connected: Bool,
                        activeAction: String? = nil, permissionsDeferred: Bool = false) -> Self {
        if connected {
            if activeAction == "permissions" { return .permissions }
            return permissionsDeferred || event?.reason == "permission_review_completed" ? .getStarted : .permissions
        }
        if ["existing_installation", "existing_runtime_needs_review", "existing_service_needs_review"].contains(event?.reason ?? "") {
            return .preflight
        }
        if runtimeReady || event?.reason == "runtime_verified" { return .connect }
        if activeAction == "install" { return .install }
        switch event?.stage {
        case "download", "verify", "install": return .install
        case "installed", "dependencies", "connect": return .connect
        default: return .preflight
        }
    }
}
