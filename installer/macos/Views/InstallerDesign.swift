import SwiftUI
import AppKit

// A restrained brand palette on native system surfaces. Do not make the
// entire installer a web-like gradient: colour is reserved for the hero,
// current phase, and the one primary action.
enum InstallerDesign {
    static let accent = Color(red: 0.28, green: 0.33, blue: 0.87)
    static let violet = Color(red: 0.49, green: 0.33, blue: 0.85)
    static let surface = Color(nsColor: .windowBackgroundColor)
    static let card = Color(nsColor: .controlBackgroundColor)
    static let stroke = Color.primary.opacity(0.09)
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
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(InstallerDesign.card, in: RoundedRectangle(cornerRadius: 14))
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
        VStack(spacing: 8) {
            Text(title)
                .font(.system(size: 30, weight: .semibold, design: .default))
                .foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
            Text(subtitle)
                .font(.system(size: 14))
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .multilineTextAlignment(.center)
        .frame(maxWidth: .infinity)
        .accessibilityAddTraits(.isHeader)
    }
}
