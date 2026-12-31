import AppKit
import SwiftUI

// An original, illustrative product scene. Never reads a conversation,
// project or live task state. Brand icons are resolved from installed apps;
// there are no bundled third-party screenshots or imitation logos.
struct RelayHero: View {
    let zh: Bool
    @Environment(\.colorScheme) private var scheme

    private func t(_ cn: String, _ en: String) -> String { zh ? cn : en }

    var body: some View {
        GeometryReader { geo in
            let scale = min(geo.size.width / 680, geo.size.height / 252)
            ZStack {
                RelayBackdrop()
                ZStack {
                    RelayCable()
                        .stroke(LinearGradient(colors: [InstallerDesign.violet, InstallerDesign.accent, .blue],
                                               startPoint: .leading, endPoint: .trailing),
                                style: StrokeStyle(lineWidth: 3, lineCap: .round))
                        .frame(width: 360, height: 64)
                        .offset(y: 8)
                    desktop
                        .rotationEffect(.degrees(3))
                        .offset(x: -196, y: -4)
                    chat
                        .rotationEffect(.degrees(-3))
                        .offset(x: 196, y: -4)
                    InstallerBrandIcon(size: 86)
                        .padding(3)
                        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 23))
                        .overlay(RoundedRectangle(cornerRadius: 23).strokeBorder(.white.opacity(scheme == .dark ? 0.2 : 0.85), lineWidth: 1.5))
                        .shadow(color: InstallerDesign.accent.opacity(0.36), radius: 16, x: 0, y: 13)
                        .offset(y: 8)
                }
                .frame(width: 680, height: 252)
                .scaleEffect(scale)
                Text(t("连接场景示意", "Illustration"))
                    .font(.system(size: 10, weight: .medium)).foregroundStyle(InstallerDesign.muted)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
                    .padding(.bottom, 12)
            }
        }
        .frame(height: 260)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(t("示意：本机 Codex 桌面应用通过 Codex on Lark 连接飞书对话", "Illustration: local Codex desktop connects to Lark chat through Codex on Lark"))
    }

    private var desktop: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 5) {
                ForEach([Color.red, .orange, .green], id: \.self) { color in
                    Circle().fill(color.opacity(0.8)).frame(width: 7, height: 7)
                }
                Spacer()
                Image(systemName: "sidebar.left").font(.system(size: 10))
            }
            .foregroundStyle(.secondary)
            .padding(.horizontal, 12).padding(.vertical, 8)
            Divider().opacity(0.45)
            HStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 13) {
                    productIcon(.codex, size: 22)
                    ForEach(["square.and.pencil", "clock", "folder", "square.grid.2x2"], id: \.self) {
                        Image(systemName: $0).font(.system(size: 10, weight: .medium))
                            .frame(width: 22).foregroundStyle(.secondary)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.top, 9).padding(.horizontal, 9)
                .frame(maxHeight: .infinity, alignment: .top)
                .background(InstallerDesign.accent.opacity(0.045))
                Rectangle().fill(InstallerDesign.stroke).frame(width: 1)
                VStack(alignment: .leading, spacing: 9) {
                    HStack {
                        Text("Codex").font(.system(size: 14, weight: .semibold))
                        Image(systemName: "chevron.down").font(.system(size: 8))
                        Spacer()
                    }
                    Text(t("检查项目状态", "Check project status"))
                        .font(.system(size: 10, weight: .medium))
                        .padding(7)
                        .background(InstallerDesign.accent.opacity(0.15), in: RoundedRectangle(cornerRadius: 8))
                        .frame(maxWidth: .infinity, alignment: .trailing)
                    HStack(alignment: .top, spacing: 5) {
                        productIcon(.codex, size: 17)
                        VStack(alignment: .leading, spacing: 6) {
                            Text(t("正在检查项目状态", "Checking project status"))
                                .font(.system(size: 10, weight: .medium))
                            HStack(spacing: 4) {
                                Image(systemName: "folder").font(.system(size: 9))
                                Text(t("读取工作区", "Reading workspace")).font(.system(size: 9))
                            }.foregroundStyle(.secondary)
                        }
                        .padding(7).frame(maxWidth: .infinity, alignment: .leading)
                        .background(InstallerDesign.accent.opacity(0.055), in: RoundedRectangle(cornerRadius: 8))
                    }
                    Spacer(minLength: 0)
                    HStack(spacing: 6) {
                        Image(systemName: "plus.circle")
                        Text(t("给 Codex 发送消息…", "Message Codex…")).lineLimit(1)
                        Spacer(minLength: 0)
                        Image(systemName: "arrow.up.circle.fill").foregroundStyle(InstallerDesign.accent)
                    }.font(.system(size: 10)).foregroundStyle(.secondary)
                        .padding(6).overlay(RoundedRectangle(cornerRadius: 9).strokeBorder(InstallerDesign.stroke))
                }
                .padding(9)
            }
        }
        .frame(width: 224, height: 194)
        .modifier(RelayPanel())
    }

    private var chat: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                productIcon(.lark, size: 24)
                Text(t("飞书", "Lark")).font(.system(size: 15, weight: .semibold))
                Spacer()
                Image(systemName: "ellipsis").font(.system(size: 12)).foregroundStyle(.secondary)
            }.padding(11)
            Divider().opacity(0.45)
            VStack(spacing: 16) {
                HStack(spacing: 7) {
                    Spacer(minLength: 0)
                    Text(t("检查项目状态", "Check project status"))
                        .font(.system(size: 10, weight: .medium))
                        .padding(9)
                        .background(InstallerDesign.accent.opacity(0.19), in: RoundedRectangle(cornerRadius: 9))
                    Image(systemName: "person.crop.circle.fill").font(.system(size: 20))
                        .foregroundStyle(InstallerDesign.accent.opacity(0.6))
                }
                HStack(alignment: .top, spacing: 7) {
                    InstallerBrandIcon(size: 26)
                    VStack(alignment: .leading, spacing: 5) {
                        Text(t("正在检查项目状态", "Checking project status"))
                            .font(.system(size: 10, weight: .medium))
                        HStack(spacing: 4) {
                            Circle().fill(InstallerDesign.accent).frame(width: 5, height: 5)
                            Text(t("本机 Codex", "Local Codex")).font(.system(size: 9))
                        }.foregroundStyle(.secondary)
                    }
                    .padding(9).background(InstallerDesign.accent.opacity(0.065), in: RoundedRectangle(cornerRadius: 9))
                    Spacer(minLength: 0)
                }
                Spacer(minLength: 0)
            }.padding(12)
        }
        .frame(width: 224, height: 176)
        .modifier(RelayPanel())
    }

    private func productIcon(_ product: RelayProduct, size: CGFloat) -> some View {
        Group {
            if let image = product.icon {
                Image(nsImage: image).resizable().scaledToFit()
            } else {
                // A neutral, readable initial is preferable to a counterfeit logo.
                Text(product == .codex ? "C" : "L")
                    .font(.system(size: size * 0.55, weight: .semibold))
                    .foregroundStyle(InstallerDesign.accent)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(InstallerDesign.accent.opacity(0.10), in: RoundedRectangle(cornerRadius: 5))
            }
        }.frame(width: size, height: size)
    }
}

private enum RelayProduct {
    case codex, lark

    fileprivate var icon: NSImage? {
        let workspace = NSWorkspace.shared
        switch self {
        case .codex:
            guard let url = workspace.urlForApplication(withBundleIdentifier: "com.openai.codex") else { return nil }
            // Current ChatGPT/Codex desktop ships the genuine Codex-specific
            // icon as a resource. A dedicated Codex app may use its app icon.
            if let icon = NSImage(contentsOf: url.appendingPathComponent("Contents/Resources/icon-codex-light.png")) { return icon }
            guard url.deletingPathExtension().lastPathComponent == "Codex" else { return nil }
            return workspace.icon(forFile: url.path)
        case .lark:
            for id in ["com.electron.lark", "com.bytedance.ee.lark"] {
                if let url = workspace.urlForApplication(withBundleIdentifier: id) {
                    return workspace.icon(forFile: url.path)
                }
            }
            return nil
        }
    }
}

private struct RelayPanel: ViewModifier {
    @Environment(\.colorScheme) private var scheme
    func body(content: Content) -> some View {
        content
            .background(InstallerDesign.card, in: RoundedRectangle(cornerRadius: 15))
            .clipShape(RoundedRectangle(cornerRadius: 15))
            .overlay(RoundedRectangle(cornerRadius: 15).strokeBorder(.white.opacity(scheme == .dark ? 0.14 : 0.86), lineWidth: 1.5))
            .shadow(color: InstallerDesign.accent.opacity(scheme == .dark ? 0.21 : 0.28), radius: 15, x: 0, y: 13)
    }
}

private struct RelayCable: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: 0, y: rect.height * 0.25))
        path.addCurve(to: CGPoint(x: rect.midX, y: rect.height * 0.73),
                      control1: CGPoint(x: rect.width * 0.15, y: 0),
                      control2: CGPoint(x: rect.width * 0.24, y: rect.height))
        path.addCurve(to: CGPoint(x: rect.maxX, y: rect.height * 0.25),
                      control1: CGPoint(x: rect.width * 0.76, y: rect.height),
                      control2: CGPoint(x: rect.width * 0.85, y: 0))
        return path
    }
}

struct RelayBackdrop: View {
    @Environment(\.colorScheme) private var scheme
    var body: some View {
        ZStack {
            LinearGradient(colors: scheme == .dark
                ? [Color(red: 0.18, green: 0.15, blue: 0.30), Color(red: 0.12, green: 0.13, blue: 0.23)]
                : [Color(red: 0.90, green: 0.88, blue: 0.98), Color(red: 0.87, green: 0.87, blue: 0.99), Color(red: 0.97, green: 0.94, blue: 0.99)],
                startPoint: .topLeading, endPoint: .bottomTrailing)
            Ellipse()
                .fill(InstallerDesign.violet.opacity(scheme == .dark ? 0.16 : 0.12))
                .frame(width: 460, height: 140)
                .blur(radius: 50).offset(y: 30)
            GeometryReader { geo in
                Path { path in
                    let w = geo.size.width, h = geo.size.height
                    path.move(to: CGPoint(x: 0, y: h * 0.84))
                    path.addQuadCurve(to: CGPoint(x: w, y: h * 0.88),
                                      control: CGPoint(x: w * 0.5, y: h * 1.14))
                    path.addLine(to: CGPoint(x: w, y: h))
                    path.addLine(to: CGPoint(x: 0, y: h))
                    path.closeSubpath()
                }.fill(InstallerDesign.surface)
            }
        }.clipped().accessibilityHidden(true)
    }
}
