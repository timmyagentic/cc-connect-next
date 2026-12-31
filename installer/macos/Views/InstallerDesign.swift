import SwiftUI
import AppKit

// A restrained brand palette on native system surfaces. Do not make the
// entire installer a web-like gradient: colour is reserved for the hero,
// current phase, and the one primary action.
enum InstallerDesign {
    private static func adaptive(light: NSColor, dark: NSColor) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua ? dark : light
        })
    }
    static let buttonBlue = Color(red: 0.28, green: 0.33, blue: 0.87)
    static let accent = adaptive(light: NSColor(srgbRed: 0.28, green: 0.33, blue: 0.87, alpha: 1),
                                 dark: NSColor(srgbRed: 0.66, green: 0.70, blue: 1, alpha: 1))
    static let success = adaptive(light: NSColor(srgbRed: 0.08, green: 0.43, blue: 0.24, alpha: 1),
                                  dark: NSColor(srgbRed: 0.43, green: 0.89, blue: 0.61, alpha: 1))
    static let muted = adaptive(light: NSColor(srgbRed: 0.34, green: 0.34, blue: 0.39, alpha: 1),
                                dark: NSColor(srgbRed: 0.73, green: 0.74, blue: 0.79, alpha: 1))
    static let violet = Color(red: 0.49, green: 0.33, blue: 0.85)
    static let surface = Color(nsColor: .windowBackgroundColor)
    static let card = Color(nsColor: .controlBackgroundColor)
    static let stroke = Color.primary.opacity(0.09)
    static func heroTop(_ scheme: ColorScheme) -> Color {
        scheme == .dark ? Color(red: 0.18, green: 0.15, blue: 0.30)
                        : Color(red: 0.90, green: 0.88, blue: 0.98)
    }
}

struct InstallerBrandIcon: View {
    var size: CGFloat
    var body: some View {
        Group {
            if let url = Bundle.main.url(forResource: "Brand", withExtension: "png"),
               let image = NSImage(contentsOf: url) {
                Image(nsImage: image).resizable().scaledToFit()
            } else {
                Image(systemName: "bubble.left.and.bubble.right.fill")
                    .resizable().scaledToFit().foregroundStyle(InstallerDesign.accent)
                    .padding(size * 0.2)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

struct InstallerCard<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 0) { content }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(InstallerDesign.accent.opacity(0.035), in: RoundedRectangle(cornerRadius: 14))
            .overlay(RoundedRectangle(cornerRadius: 14).strokeBorder(InstallerDesign.stroke))
    }
}

struct InstallerStatusPill: View {
    var title: String
    var symbol: String
    var color: Color
    var body: some View {
        Label(title, systemImage: symbol)
            .font(.system(size: 12, weight: .medium))
            .foregroundStyle(color)
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(color.opacity(0.10), in: Capsule())
            .fixedSize(horizontal: false, vertical: true)
    }
}

struct InstallerPageTitle: View {
    var title: String
    var subtitle: String
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.system(size: 32, weight: .bold)).tracking(-0.6)
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
            Text(subtitle)
                .font(.system(size: 14))
                .foregroundStyle(InstallerDesign.muted)
                .fixedSize(horizontal: false, vertical: true)
        }
        .multilineTextAlignment(.leading)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityAddTraits(.isHeader)
    }
}

// Native Button keeps keyboard, focus and accessibility semantics.
struct RelayPrimaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 12) {
            configuration.label
            Image(systemName: "arrow.right").font(.system(size: 13, weight: .semibold))
                .accessibilityHidden(true)
        }
        .font(.system(size: 14, weight: .semibold))
        .fixedSize(horizontal: true, vertical: false)
        .foregroundStyle(enabled ? Color.white : Color.secondary)
        .padding(.horizontal, 16).padding(.vertical, 12)
        .background(
            LinearGradient(colors: enabled
                           ? [InstallerDesign.buttonBlue, Color(red: 0.13, green: 0.19, blue: 0.72)]
                           : [Color.primary.opacity(0.08), Color.primary.opacity(0.08)],
                           startPoint: .topLeading, endPoint: .bottomTrailing),
            in: RoundedRectangle(cornerRadius: 12))
        .opacity(configuration.isPressed ? 0.82 : 1)
    }
}
