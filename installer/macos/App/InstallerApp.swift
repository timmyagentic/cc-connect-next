import SwiftUI

@main struct InstallerApp: App {
    var body: some Scene {
        WindowGroup("Codex on Lark Installer") { ContentView() }
            .windowResizability(.contentMinSize)
            .defaultSize(width: 780, height: 600)
    }
}
