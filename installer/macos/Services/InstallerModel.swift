import AppKit
import Combine
import Foundation

@MainActor final class InstallerModel: ObservableObject {
    @Published var event: InstallEvent?
    @Published var connected: InstallEvent?
    @Published var runtimeReady = false
    @Published var busy = false
    @Published private(set) var activeAction: String?
    @Published var failure: String?
    @Published var project: URL?
    @Published var consentLarkCLI = false
    @Published var confirmFullAccess = false
    @Published var confirmNewScan = false
    @Published var permissionsDeferred = false
    private var process: Process?
    private var output: Pipe?
    private var pending = Data()
    private var generation = UUID()
    private var didReadEOF = false
    private var exitStatus: Int32?

    func chooseProject() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        if panel.runModal() == .OK, let selected = panel.url {
            // Full Access consent applies to the selected project, not a
            // different folder chosen later.
            if project?.standardizedFileURL != selected.standardizedFileURL {
                confirmFullAccess = false
                confirmNewScan = false
            }
            project = selected
        }
    }

    func run(_ action: String) {
        guard !busy else { return }
        let helper = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/col-installer").path
        guard FileManager.default.isExecutableFile(atPath: helper) else { failure = "Installer component missing."; return }
        var args = ["--action", action]
        if action == "connect" {
            guard let project else { return }
            args += ["--project-dir", project.path]
            if consentLarkCLI { args += ["--install-lark-cli"] }
            if confirmFullAccess { args += ["--confirm-full-access"] }
            if confirmNewScan { args += ["--confirm-new-scan"] }
            confirmNewScan = false
        }
        let p = Process(), pipe = Pipe()
        let token = UUID()
        generation = token
        p.executableURL = URL(fileURLWithPath: helper)
        p.arguments = args
        p.standardOutput = pipe
        p.standardError = FileHandle.nullDevice
        p.standardInput = FileHandle.nullDevice
        output = pipe; process = p; activeAction = action; busy = true; failure = nil; pending = Data(); didReadEOF = false; exitStatus = nil
        if action == "connect" { connected = nil; permissionsDeferred = false }
        if action == "permissions" { permissionsDeferred = false }
        pipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let bytes = handle.availableData
            if bytes.isEmpty { handle.readabilityHandler = nil }
            DispatchQueue.main.async { self?.receive(bytes, token: token) }
        }
        p.terminationHandler = { [weak self] finished in
            DispatchQueue.main.async {
                guard let self, self.generation == token else { return }
                self.exitStatus = finished.terminationStatus
                self.finishIfReady()
            }
        }
        do { try p.run() } catch { busy = false; activeAction = nil; failure = "无法启动安装器。 / Could not start installer."; process = nil; pipe.fileHandleForReading.readabilityHandler = nil }
    }

    private func receive(_ bytes: Data, token: UUID) {
        guard token == generation else { return }
        if bytes.isEmpty { didReadEOF = true; finishIfReady(); return }
        pending.append(bytes)
        while let newline = pending.firstIndex(of: 10) {
            let line = Data(pending[..<newline]); pending.removeSubrange(...newline)
            if let decoded = try? JSONDecoder().decode(InstallEvent.self, from: line), decoded.schema_version == 1 {
                event = decoded
                if decoded.reason == "runtime_verified" { runtimeReady = true }
                if decoded.reason == "fresh_install" || decoded.reason == "existing_installation" || decoded.reason == "existing_runtime_needs_review" { runtimeReady = false; connected = nil; permissionsDeferred = false }
                if decoded.stage == "connected" && decoded.service_ready { connected = decoded }
            }
        }
    }

    private func finishIfReady() {
        guard didReadEOF, let status = exitStatus else { return }
        busy = false; activeAction = nil; process = nil; output = nil
        if status != 0 && event?.status != "blocked" {
            failure = "安装步骤未完成，可重新检查后继续。 / Step did not finish. Check and resume."
        }
    }

    func cancel() { if process?.isRunning == true { process?.terminate() } }
}
