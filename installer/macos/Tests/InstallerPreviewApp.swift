import SwiftUI
import AppKit
import CoreImage
import CoreImage.CIFilterBuiltins

// Compile separately from production InstallerApp.swift. All connected/QR
// stages in this target are illustrative fixtures, never service evidence.
@main @MainActor struct InstallerPreviewApp: App {
    private let model: InstallerModel
    init() {
        let fixture = ProcessInfo.processInfo.environment["COL_UI_FIXTURE"] ?? "welcome"
        let m = InstallerModel()
        func event(_ stage: String, _ status: String, _ reason: String, ready: Bool = false, qr: String? = nil) -> InstallEvent {
            InstallEvent(schema_version: 1, stage: stage, status: status, reason: reason,
                         target_version: "v0.5.0-beta.12", architecture: "arm64", runtime_path: nil,
                         existing_paths: nil, service_ready: ready, reply_verified: false,
                         qr_image: qr, project: ready ? "Example project" : nil,
                         bot_name: ready ? "Codex on Lark (example)" : nil, chat_url: nil)
        }
        switch fixture {
        case "install":
            m.event = event("verify", "running", "")
            m.busy = true
        case "connect", "blocked":
            m.event = fixture == "blocked" ? event("connect", "blocked", "lark_cli_required") : event("inspect", "ready", "runtime_verified")
            m.runtimeReady = true
            m.project = URL(fileURLWithPath: "/tmp/example-project")
            m.confirmFullAccess = fixture == "blocked"
        case "qr":
            let filter = CIFilter.qrCodeGenerator()
            filter.message = Data("DESIGN PREVIEW ONLY - NOT A BOT QR".utf8)
            let qrPath = FileManager.default.temporaryDirectory.appendingPathComponent("col-preview-qr-\(ProcessInfo.processInfo.processIdentifier).png")
            if let image = filter.outputImage?.transformed(by: CGAffineTransform(scaleX: 8, y: 8)),
               let cg = CIContext().createCGImage(image, from: image.extent),
               let png = NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]) {
                try? png.write(to: qrPath)
            }
            m.event = event("connect", "user_action_required", "scan_qr", qr: qrPath.path)
            m.runtimeReady = true; m.busy = true
        case "permissions", "ready":
            let connected = event("connected", "ready", "bot_verified_online", ready: true)
            m.event = connected; m.connected = connected; m.runtimeReady = true
            m.permissionsDeferred = fixture == "ready"
        default:
            m.event = event("inspect", "ready", "fresh_install")
        }
        model = m
    }
    var body: some Scene {
        WindowGroup("Codex on Lark — design preview") {
            ContentView(model: model)
                .preferredColorScheme(ProcessInfo.processInfo.environment["COL_UI_THEME"] == "dark" ? .dark : nil)
                .allowsHitTesting(false)
        }
            .windowResizability(.contentMinSize)
            .defaultSize(width: 780, height: 600)
    }
}
