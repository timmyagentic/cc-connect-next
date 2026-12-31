import SwiftUI
import AppKit

@MainActor struct ContentView: View {
    @StateObject private var model: InstallerModel
    @State private var showDetails = false
    @Environment(\.colorScheme) private var colorScheme

    init() { _model = StateObject(wrappedValue: InstallerModel()) }
    // Also used by the isolated, non-distributed visual regression harness.
    init(model: InstallerModel) { _model = StateObject(wrappedValue: model) }

    private var event: InstallEvent? { model.event }
    private var zh: Bool { Locale.preferredLanguages.first?.hasPrefix("zh") == true }
    private func t(_ cn: String, _ en: String) -> String { zh ? cn : en }
    private var blockedExisting: Bool {
        ["existing_installation", "existing_runtime_needs_review", "existing_service_needs_review"].contains(event?.reason ?? "")
    }
    private var installed: Bool {
        model.runtimeReady || ["runtime_verified", "scan_qr", "setup_incomplete", "lark_cli_required",
            "lark_cli_install_failed", "previous_scan_unconfirmed", "bot_verified_online",
            "permission_review_completed", "checking_codex_and_binding"].contains(event?.reason ?? "") || model.connected != nil
    }
    private var step: InstallerStep {
        InstallerStep.resolve(event: event, runtimeReady: installed, connected: model.connected != nil,
                              activeAction: model.activeAction, permissionsDeferred: model.permissionsDeferred)
    }
    private var phaseNames: [String] {
        [t("欢迎", "Welcome"), t("安装", "Install"), t("连接", "Connect"),
         t("可选权限", "Permissions"), t("开始", "Ready")]
    }
    private var welcome: Bool { step == .preflight && !blockedExisting }
    private var qr: NSImage? {
        guard model.busy, let path = event?.qr_image else { return nil }
        return NSImage(contentsOfFile: path)
    }
    private var canConnect: Bool {
        !model.busy && model.project != nil && model.confirmFullAccess &&
        (event?.reason != "previous_scan_unconfirmed" || model.confirmNewScan)
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            ScrollView {
                if welcome {
                    welcomePage
                } else {
                    page
                        .frame(maxWidth: 560)
                        .frame(maxWidth: .infinity)
                        .padding(.horizontal, 36)
                        .padding(.vertical, 18)
                }
            }
            footer
        }
        .background(InstallerDesign.surface)
        .tint(InstallerDesign.accent)
        .frame(minWidth: 650, minHeight: 540)
        .task { if model.event == nil { model.run("inspect") } }
        .onDisappear { model.cancel() }
    }

    private var header: some View {
        HStack(spacing: 10) {
            InstallerBrandIcon(size: 39)
            Text("Codex on Lark").font(.system(size: 19, weight: .semibold))
            Spacer()
            if !welcome {
                Text(phaseNames[step.rawValue])
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(InstallerDesign.muted)
            }
            Text(String(format: "%02d / 05", step.rawValue + 1))
                .font(.system(size: 12, weight: .medium, design: .monospaced))
                .foregroundStyle(InstallerDesign.muted)
                .accessibilityLabel(t("步骤 \(step.rawValue + 1) / 5", "Step \(step.rawValue + 1) of 5"))
        }
        .padding(.horizontal, 32).padding(.top, 13).padding(.bottom, 12)
        .background(welcome ? InstallerDesign.heroTop(colorScheme) : InstallerDesign.accent.opacity(0.045))
    }

    @ViewBuilder private var page: some View {
        if blockedExisting && model.connected == nil {
            existingPage
        } else {
            switch step {
            case .preflight: welcomePage
            case .install: installationPage
            case .connect:
                if let qr { qrPage(qr) } else { connectionPage }
            case .permissions: permissionPage
            case .getStarted: readyPage
            }
        }
    }

    private var welcomePage: some View {
        VStack(alignment: .leading, spacing: 15) {
            RelayHero(zh: zh)
            HStack(alignment: .bottom, spacing: 20) {
                VStack(alignment: .leading, spacing: 11) {
                    Text(t("让飞书成为\nCodex 的工作界面", "Make Lark your\nCodex workspace"))
                        .font(.system(size: 36, weight: .bold)).tracking(-1)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityAddTraits(.isHeader)
                    Text(t("从飞书发起任务，Codex 始终在你的 Mac 上工作。", "Start tasks in Lark. Codex keeps working on your Mac."))
                        .font(.system(size: 14))
                        .foregroundStyle(InstallerDesign.muted)
                        .fixedSize(horizontal: false, vertical: true)
                    Label(t("本机运行 · 由你授权", "Runs locally · You authorize access"), systemImage: "checkmark.shield")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(InstallerDesign.accent)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                if !model.busy {
                    VStack(alignment: .trailing, spacing: 9) {
                        primary(t("开始安装", "Start installation")) { model.run("install") }
                            .disabled(event?.reason != "fresh_install")
                        Button(t("重新检查", "Check again")) { model.run("inspect") }
                            .buttonStyle(.plain).foregroundStyle(InstallerDesign.muted).font(.caption)
                            .accessibilityLabel(t("重新检查", "Check again"))
                    }
                }
            }
            .padding(.horizontal, 32)
            .padding(.bottom, 8)
        }
    }

    private var installationPage: some View {
        VStack(alignment: .leading, spacing: 18) {
            InstallerBrandIcon(size: 64)
            InstallerPageTitle(title: t("正在准备运行程序", "Preparing your runtime"),
                               subtitle: t("安装同版签名程序并校验完整性。不会覆盖已有配置或对话记录。", "Install the matching signed runtime and verify its integrity. Existing configuration and history are not overwritten."))
            InstallerCard {
                installRow("arrow.down.circle", t("获取运行程序", "Get the runtime"), completed: ["verify", "installed"].contains(event?.stage ?? ""), running: model.busy && event?.stage != "verify")
                Divider().padding(.vertical, 8)
                installRow("checkmark.shield", t("验证签名与完整性", "Verify signature and integrity"), completed: event?.reason == "runtime_verified", running: model.busy && event?.stage == "verify")
            }
            if model.busy {
                Text(t("请保持安装器打开；你可以取消并稍后继续。", "Keep this window open. You can cancel and resume later."))
                    .font(.callout).foregroundStyle(InstallerDesign.muted).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var existingPage: some View {
        VStack(spacing: 20) {
            Image(systemName: "exclamationmark.shield").font(.system(size: 56, weight: .light))
                .foregroundStyle(.orange)
            InstallerPageTitle(title: t("发现已有安装", "An installation already exists"),
                               subtitle: t("此安装器不会覆盖你的程序、配置或对话记录。请先通过原安装方式升级或进行显式迁移。", "This installer protects your runtime, configuration and history. Upgrade through your existing installer or follow the explicit migration guide."))
            InstallerStatusPill(title: t("已保护已有数据", "Existing data protected"), symbol: "lock.shield", color: .orange)
            if let paths = event?.existing_paths, !paths.isEmpty {
                DisclosureGroup(t("查看检测到的安装", "View detected installations")) {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(paths, id: \.self) { path in
                            Text(path).font(.caption.monospaced()).textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }.padding(.top, 8)
                }
            }
        }
    }

    private var connectionPage: some View {
        VStack(alignment: .leading, spacing: 12) {
            InstallerStatusPill(title: t("运行程序已验证", "Runtime verified"), symbol: "checkmark.shield.fill", color: InstallerDesign.success)
            InstallerPageTitle(title: t("连接你的项目", "Connect your project"),
                               subtitle: t("选择 Codex 的工作目录，确认访问方式，然后使用飞书扫码。", "Choose Codex’s working folder, confirm its access, then scan with Feishu or Lark."))
            InstallerCard {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "folder.fill").font(.system(size: 22)).foregroundStyle(InstallerDesign.accent)
                        .frame(width: 34)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(t("项目文件夹", "Project folder")).font(.system(size: 14, weight: .semibold))
                        if let project = model.project {
                            Text(project.lastPathComponent).font(.system(size: 13, weight: .medium))
                            Text(project.path).font(.caption.monospaced()).foregroundStyle(InstallerDesign.muted)
                                .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                        } else {
                            Text(t("选择一个项目供 Codex 工作。", "Choose a folder for Codex to work in."))
                                .font(.system(size: 13)).foregroundStyle(InstallerDesign.muted).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    Spacer(minLength: 10)
                    Button(model.project == nil ? t("选择…", "Choose…") : t("更改…", "Change…")) { model.chooseProject() }
                        .disabled(model.busy)
                        .accessibilityLabel(t("选择项目文件夹", "Choose project folder"))
                        .accessibilityIdentifier("choose-project-folder")
                }
                Divider().padding(.vertical, 8)
                Toggle(isOn: $model.confirmFullAccess) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(t("新项目使用 Full Access", "Use Full Access for a new project"))
                            .font(.system(size: 14, weight: .medium)).fixedSize(horizontal: false, vertical: true)
                        Text(t("无需逐步审批，Codex 可按系统权限执行命令、联网并访问项目外文件。", "Codex may run commands, access the network and files outside the project within macOS permissions, without per-step approval."))
                            .font(.system(size: 12)).foregroundStyle(InstallerDesign.muted).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .toggleStyle(.checkbox).disabled(model.busy)
                .accessibilityLabel(t("新项目使用 Full Access", "Use Full Access for a new project"))
                .accessibilityHint(t("无需逐步审批，Codex 可按系统权限执行命令、联网并访问项目外文件。", "Codex may run commands, access the network and files outside the project within macOS permissions, without per-step approval."))
                .accessibilityIdentifier("confirm-full-access")
                Divider().padding(.vertical, 8)
                Toggle(isOn: $model.consentLarkCLI) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(t("需要时安装官方 Lark CLI", "Install official Lark CLI if needed"))
                            .font(.system(size: 14, weight: .medium)).fixedSize(horizontal: false, vertical: true)
                        Text(t("允许通过 npm 安装或升级；已有兼容版本将直接复用。", "Allow installation or upgrade via npm; reuse an existing compatible version."))
                            .font(.system(size: 12)).foregroundStyle(InstallerDesign.muted).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .toggleStyle(.checkbox).disabled(model.busy)
                .accessibilityLabel(t("需要时安装官方 Lark CLI", "Install official Lark CLI if needed"))
                .accessibilityHint(t("允许通过 npm 安装或升级；已有兼容版本将直接复用。", "Allow installation or upgrade via npm; reuse an existing compatible version."))
                .accessibilityIdentifier("consent-lark-cli")
                if event?.reason == "previous_scan_unconfirmed" {
                    Divider().padding(.vertical, 8)
                    Toggle(isOn: $model.confirmNewScan) {
                        Text(t("我已确认之前扫码未保存，允许重新扫码。", "I checked that the previous scan was not saved; allow a new scan."))
                            .fixedSize(horizontal: false, vertical: true)
                    }.toggleStyle(.checkbox).disabled(model.busy)
                        .accessibilityLabel(t("已确认之前扫码未保存，允许重新扫码", "I checked that the previous scan was not saved; allow a new scan"))
                        .accessibilityIdentifier("confirm-new-scan")
                }
            }
        }
    }

    private func qrPage(_ qr: NSImage) -> some View {
        VStack(spacing: 20) {
            InstallerPageTitle(title: t("用飞书扫一扫", "Scan with Feishu or Lark"),
                               subtitle: t("扫码完成绑定，安装器会验证机器人是否在线。不要将二维码分享给他人。", "Scan to link your bot. The installer will verify it is online. Do not share this QR code."))
            Image(nsImage: qr).interpolation(.none).resizable().scaledToFit()
                .frame(width: 208, height: 208)
                .padding(16).background(Color.white, in: RoundedRectangle(cornerRadius: 18))
                .overlay(RoundedRectangle(cornerRadius: 18).strokeBorder(InstallerDesign.stroke))
                .accessibilityLabel(t("飞书绑定二维码", "Feishu registration QR code"))
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text(t("等待扫码确认", "Waiting for scan confirmation")).font(.callout).foregroundStyle(InstallerDesign.muted)
            }
        }
    }

    private var permissionPage: some View {
        VStack(alignment: .leading, spacing: 17) {
            InstallerStatusPill(title: t("机器人已验证在线", "Bot confirmed online"), symbol: "checkmark.circle.fill", color: InstallerDesign.success)
            InstallerPageTitle(title: t("按需开启 Mac 权限", "Enable permissions if needed"),
                               subtitle: t("仅聊天无需额外权限。需要 Codex 操作界面时再开启对应能力，你也可以稍后设置。", "Chat works without extra permissions. Enable only what you need for desktop tasks, or set them up later."))
            InstallerCard {
                permissionRow("accessibility", t("辅助功能", "Accessibility"), t("点击与输入 Mac 应用", "Click and type in Mac apps"))
                Divider().padding(.vertical, 10)
                permissionRow("rectangle.dashed", t("屏幕录制", "Screen recording"), t("让 Codex 查看任务所需屏幕", "Let Codex see the screen during tasks"))
                Divider().padding(.vertical, 10)
                permissionRow("folder", t("文件和文件夹 · 自动化", "Files and folders · Automation"), t("只在对应任务需要时授权", "Grant only when a task requires it"))
            }
        }
    }

    private var readyPage: some View {
        VStack(alignment: .leading, spacing: 14) {
            ZStack {
                Circle().fill(InstallerDesign.accent.opacity(0.08)).frame(width: 92, height: 92)
                InstallerBrandIcon(size: 66)
                Image(systemName: "checkmark.circle.fill").font(.system(size: 26))
                    .foregroundStyle(InstallerDesign.success).background(InstallerDesign.surface, in: Circle())
                    .offset(x: 30, y: 30)
            }
            InstallerPageTitle(title: t("连接完成，开始工作", "Connected. Ready to work."),
                               subtitle: t("机器人已验证在线。请在飞书发送一次只读任务，确认收到真正的回复。", "Your bot is confirmed online. Send a read-only task in chat to verify a real reply."))
            if let ready = model.connected, ready.bot_name != nil || ready.project != nil {
                InstallerCard {
                    if let name = ready.bot_name { featureRow("bubble.left.and.bubble.right", t("机器人", "Bot"), name) }
                    if let name = ready.project {
                        if ready.bot_name != nil { Divider().padding(.vertical, 11) }
                        featureRow("folder", t("项目", "Project"), name)
                    }
                }
            }
            Text(t("你可以随时按需设置 Mac 权限。", "You can review optional Mac permissions at any time."))
                .font(.callout).foregroundStyle(InstallerDesign.muted)
        }
    }

    private func featureRow(_ symbol: String, _ title: String, _ detail: String) -> some View {
        HStack(alignment: .top, spacing: 13) {
            Image(systemName: symbol).font(.system(size: 19, weight: .medium))
                .foregroundStyle(InstallerDesign.accent).frame(width: 32, height: 30)
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.system(size: 14, weight: .semibold))
                Text(detail).font(.system(size: 13)).foregroundStyle(InstallerDesign.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
    }

    private func permissionRow(_ symbol: String, _ title: String, _ detail: String) -> some View {
        HStack(alignment: .center, spacing: 12) {
            Image(systemName: symbol).font(.system(size: 17, weight: .medium)).foregroundStyle(InstallerDesign.accent)
                .frame(width: 32, height: 32)
                .background(InstallerDesign.accent.opacity(0.08), in: RoundedRectangle(cornerRadius: 9))
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(.system(size: 14, weight: .medium))
                Text(detail).font(.system(size: 12)).foregroundStyle(InstallerDesign.muted).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 8)
            Text(t("可选", "Optional")).font(.caption).foregroundStyle(InstallerDesign.muted)
        }
    }

    private func installRow(_ symbol: String, _ title: String, completed: Bool, running: Bool) -> some View {
        HStack(spacing: 12) {
            Image(systemName: symbol).font(.system(size: 21)).foregroundStyle(InstallerDesign.accent).frame(width: 32)
            Text(title).font(.system(size: 14, weight: .medium))
            Spacer()
            if completed {
                Image(systemName: "checkmark.circle.fill").foregroundStyle(InstallerDesign.success)
                    .accessibilityLabel(t("已完成", "Complete"))
            } else if running {
                ProgressView().controlSize(.small)
            } else {
                Text(t("等待", "Pending")).font(.caption).foregroundStyle(InstallerDesign.muted)
            }
        }
    }

    private var footer: some View {
        VStack(alignment: .leading, spacing: 11) {
            if !welcome || showDetails || model.failure != nil { Divider().opacity(0.65) }
            if let failure = model.failure {
                statusBanner(failure, color: .red, symbol: "exclamationmark.circle")
            }
            if let reason = event?.reason, event?.status == "blocked", !blockedExisting || model.connected != nil {
                statusBanner(statusMessage(reason), color: .orange, symbol: "exclamationmark.triangle")
            }
            if showDetails {
                VStack(alignment: .leading, spacing: 4) {
                    Text(t("版本", "Version") + ": " + (event?.target_version ?? "—"))
                    Text(t("架构", "Architecture") + ": " + (event?.architecture ?? "—"))
                    let stage = event?.stage ?? "—"
                    let status = event?.status ?? "—"
                    Text("\(t("阶段", "Stage")): \(stage) · \(status)")
                    if let reason = event?.reason { Text(t("状态码", "Status code") + ": " + reason) }
                }
                .font(.caption.monospaced()).foregroundStyle(InstallerDesign.muted)
                .textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                .padding(10).background(InstallerDesign.card, in: RoundedRectangle(cornerRadius: 9))
            }
            HStack(spacing: 12) {
                Button {
                    showDetails.toggle()
                } label: {
                    Label(t("技术详情", "Details"), systemImage: showDetails ? "chevron.up" : "info.circle")
                        .font(.system(size: 12))
                }.buttonStyle(.plain).foregroundStyle(InstallerDesign.muted)
                    .accessibilityLabel(t("技术详情", "Technical details"))
                    .accessibilityIdentifier("technical-details")
                if welcome {
                    Text(t("独立社区项目", "Independent community project"))
                        .font(.system(size: 11)).foregroundStyle(InstallerDesign.muted)
                }
                Spacer()
                if model.busy {
                    ProgressView().controlSize(.small)
                    Text(t("处理中…", "Working…")).font(.caption).foregroundStyle(InstallerDesign.muted)
                    Button(t("取消", "Cancel")) { model.cancel() }
                        .accessibilityLabel(t("取消", "Cancel"))
                } else if !welcome {
                    footerActions
                }
            }
        }
        .padding(.horizontal, 28).padding(.bottom, 18)
        .background(InstallerDesign.surface)
    }

    @ViewBuilder private var footerActions: some View {
        if blockedExisting && model.connected == nil {
            Button(t("重新检查", "Check again")) { model.run("inspect") }
                .accessibilityLabel(t("重新检查", "Check again"))
            Link(t("升级指南", "Upgrade guide"), destination: URL(string:"https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#upgrading-from-cc-connect-next")!)
                .buttonStyle(RelayPrimaryButtonStyle())
        } else {
            switch step {
            case .preflight:
                Button(t("重新检查", "Check again")) { model.run("inspect") }
                    .accessibilityLabel(t("重新检查", "Check again"))
                primary(t("开始安装", "Install & continue")) { model.run("install") }
                    .disabled(event?.reason != "fresh_install")
            case .install:
                Button(t("重新检查", "Check again")) { model.run("inspect") }
                    .accessibilityLabel(t("重新检查", "Check again"))
                primary(t("重试安装", "Retry installation")) { model.run("install") }
            case .connect:
                Button(t("重新检查", "Check again")) { model.run("inspect") }
                    .accessibilityLabel(t("重新检查", "Check again"))
                primary(t("连接飞书", "Connect Feishu / Lark")) { model.run("connect") }
                    .disabled(!canConnect)
            case .permissions:
                Button(t("稍后再说", "Maybe later")) { model.permissionsDeferred = true }
                    .accessibilityLabel(t("稍后再说", "Maybe later"))
                primary(t("查看权限", "Review permissions")) { model.run("permissions") }
            case .getStarted:
                Button(t("查看 Mac 权限", "Review Mac permissions")) { model.run("permissions") }
                    .accessibilityLabel(t("查看 Mac 权限", "Review Mac permissions"))
                if let url = model.connected?.chat_url.flatMap(URL.init(string:)), url.scheme == "https" {
                    Link(t("打开飞书", "Open chat"), destination: url)
                        .buttonStyle(RelayPrimaryButtonStyle()).keyboardShortcut(.defaultAction)
                        .accessibilityLabel(t("打开飞书", "Open chat"))
                } else {
                    Button(t("完成", "Done")) { NSApp.keyWindow?.performClose(nil) }
                        .buttonStyle(RelayPrimaryButtonStyle()).keyboardShortcut(.defaultAction)
                        .accessibilityLabel(t("完成", "Done"))
                }
            }
        }
    }

    private func primary(_ label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(label).fontWeight(.semibold).fixedSize(horizontal: true, vertical: false).frame(minWidth: 126)
        }
        .buttonStyle(RelayPrimaryButtonStyle()).keyboardShortcut(.defaultAction)
        .accessibilityLabel(label)
        .accessibilityIdentifier("primary-action")
    }

    private func statusBanner(_ message: String, color: Color, symbol: String) -> some View {
        HStack(alignment: .top, spacing: 9) {
            Image(systemName: symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(color)
            Text(message).font(.system(size: 12)).foregroundStyle(.primary)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(10).background(color.opacity(0.09), in: RoundedRectangle(cornerRadius: 10))
    }

    private func statusMessage(_ reason: String) -> String {
        switch reason {
        case "full_access_confirmation_required": return t("新项目的 Full Access 需要明确确认。", "Confirm Full Access before creating a new project.")
        case "existing_config_needs_review": return t("现有配置不是可安全恢复的同项目绑定；不会覆盖或重新扫码。", "The existing configuration cannot be safely resumed; it will not be overwritten or rescanned.")
        case "npm_required": return t("尚未安装 npm。请通过官方渠道安装 Node.js，再继续。", "npm was not found. Install Node.js using an official method and resume.")
        case "codex_login_required": return t("打开 Codex 或 ChatGPT 桌面 App 登录，再继续。", "Open Codex or ChatGPT desktop and sign in, then resume.")
        case "codex_check_failed": return t("Codex 环境检测失败，请检查或更新桌面 App 再继续。", "Codex preflight failed. Check or update the desktop app and resume.")
        case "lark_cli_required": return t("需要官方 Lark CLI。勾选上方安装或升级选项，或自行安装后再连接。", "Official Lark CLI is required. Allow installation above or install it yourself, then connect again.")
        case "lark_cli_install_failed": return t("Lark CLI 安装未完成，请检查 npm 和网络后重试。", "Lark CLI installation did not finish. Check npm and network access, then retry.")
        case "setup_incomplete": return t("配置或连接尚未完成。检查 Codex 登录和 Lark CLI 后继续相同项目；不会盲目重绑。", "Setup not confirmed. Check Codex sign-in and Lark CLI, then resume the same project.")
        case "previous_scan_unconfirmed": return t("之前的扫码结果未确认；确认未创建机器人后再重新扫码。", "Previous scan is uncertain. Check that it did not create a bot before scanning again.")
        case "existing_service_needs_review": return t("当前服务需要检查，无法安全打开授权助手。", "The current service needs review before opening the permissions assistant safely.")
        case "another_installation": return t("另一安装步骤在进行中。", "Another installer is running.")
        case "resume_original_project": return t("请选择之前设置的同一个项目文件夹。", "Choose the original project folder to resume.")
        case "permission_setup_deferred": return t("授权助手尚未完成，可稍后重试。", "Permission review did not finish. You can retry later.")
        case "checksum_mismatch", "manifest_mismatch", "signature_or_version_invalid":
            return t("安全验证未通过。安装已停止，请从可信发布入口获取正确版本后重试。", "Security verification failed. Installation stopped. Get the correct version from a trusted release and retry.")
        default: return t("当前步骤未完成，可重新检查后继续。", "This step did not finish. Check again and resume.")
        }
    }
}
