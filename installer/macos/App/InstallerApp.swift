import SwiftUI

@main struct InstallerApp: App {
    var body: some Scene {
        WindowGroup("Codex on Lark Installer") { ContentView() }
            .windowResizability(.contentMinSize)
            .defaultSize(width: 760, height: 500)
    }
}
