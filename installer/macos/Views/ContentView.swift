import SwiftUI
import AppKit

struct ContentView: View {
    @StateObject private var model = InstallerModel()
    private var event: InstallEvent? { model.event }
    private var installed: Bool { model.runtimeReady || ["runtime_verified", "scan_qr", "setup_incomplete", "lark_cli_required", "lark_cli_install_failed", "previous_scan_unconfirmed", "bot_verified_online", "permission_review_completed", "checking_codex_and_binding"].contains(event?.reason ?? "") || model.connected != nil }
    private var blockedExisting: Bool { ["existing_installation", "existing_runtime_needs_review", "existing_service_needs_review"].contains(event?.reason ?? "") }
    private var zh: Bool { Locale.preferredLanguages.first?.hasPrefix("zh") == true }
    private func t(_ cn: String, _ en: String) -> String { zh ? cn : en }
    private var phases: [(String,String)] { [("checkmark.shield",t("检查环境","Preflight")),("arrow.down.circle",t("安装程序","Install")),("qrcode",t("连接飞书","Connect")),("hand.raised",t("按需授权","Permissions")),("bubble.left.and.bubble.right",t("开始工作","Get started"))] }
    private var step: Int {
        InstallerStep.resolve(event: event, runtimeReady: installed,
                              connected: model.connected != nil,
                              reviewingPermissions: model.activeAction == "permissions").rawValue
    }
    var body: some View {
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 20) {
                HStack(spacing: 10) {
                    if let iconURL = Bundle.main.url(forResource: "Brand", withExtension: "png"), let icon = NSImage(contentsOf: iconURL) { Image(nsImage: icon).resizable().scaledToFit().frame(width: 40,height:40) }
                    VStack(alignment: .leading, spacing: 2) { Text("Codex on Lark").font(.headline); Text(t("官方安装器","Installer")).font(.caption).foregroundStyle(.secondary) }
                }
                Divider()
                ForEach(phases.indices, id: \.self) { idx in
                    Label(phases[idx].1, systemImage: idx < step ? "checkmark.circle.fill" : phases[idx].0)
                        .font(.system(size: 14, weight: idx == step ? .semibold : .regular))
                        .foregroundStyle(idx == step ? Color.accentColor : (idx < step ? Color.primary : Color.secondary))
                }
                Spacer()
                Text(event?.target_version ?? "").font(.caption.monospaced()).foregroundStyle(.secondary)
                Text(event?.architecture == "arm64" ? "Apple silicon" : event?.architecture == "amd64" ? "Intel" : "macOS").font(.caption).foregroundStyle(.secondary)
            }.padding(24).frame(width: 215).background(.regularMaterial)
            Divider()
            VStack(alignment: .leading, spacing: 12) {
                // Keep the main action and the complete security explanation
                // in a scrollable body. A blocked status must never compress
                // a consent label into a single truncated line.
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        Text(t("让飞书成为 Codex 的工作界面","Bring Codex into Lark")).font(.largeTitle.bold()).fixedSize(horizontal: false, vertical: true)
                        Text(t("一个本机服务，一套安装流程。扫码、登录和系统授权由你确认。","One local service, one installation flow. You confirm sign-in, QR and macOS permissions.")).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                        if let ready = model.connected {
                            Label(t("机器人已验证在线","Bot confirmed online"),systemImage:"checkmark.circle.fill").foregroundStyle(.green).font(.title3.weight(.semibold))
                            if let project = ready.project { Text(t("项目：","Project: ") + project) }
                            if let name = ready.bot_name { Text(t("机器人：","Bot: ") + name) }
                            Text(t("发送一次只读任务，验证真正收到了回复。聊天无需录屏或辅助功能授权。","Send a read-only first task to verify an actual reply. Chat needs neither screen recording nor accessibility.")).foregroundStyle(.secondary)
                            if let url = ready.chat_url.flatMap(URL.init(string:)), url.scheme == "https" { Link(t("打开飞书对话","Open chat"), destination:url).buttonStyle(.borderedProminent) }
                            Button(t("按需设置 macOS 权限","Review optional macOS permissions")) { model.run("permissions") }.disabled(model.busy)
                        } else if blockedExisting {
                            Label(t("发现已有安装","Existing installation detected"), systemImage:"exclamationmark.shield").font(.title3)
                            Text(t("不会覆盖你的运行程序、配置或对话记录。按照现有安装方式升级；旧版需要显式迁移。","Your existing runtime, configuration and history will not be overwritten. Upgrade through its original installation method or follow the explicit legacy migration.")).fixedSize(horizontal:false,vertical:true)
                            if let paths=event?.existing_paths { ScrollView { VStack(alignment:.leading,spacing:5) { ForEach(paths,id:\.self) { Text($0).font(.caption.monospaced()).textSelection(.enabled) } } }.frame(maxHeight:110) }
                            Link(t("打开官方升级指南","Open upgrade guide"),destination:URL(string:"https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#upgrading-from-cc-connect-next")!)
                        } else if let path=event?.qr_image, let qr=NSImage(contentsOfFile:path), model.busy {
                            HStack(alignment:.top,spacing:20){Image(nsImage:qr).interpolation(.none).resizable().scaledToFit().frame(width:184,height:184).background(.white).accessibilityLabel(t("飞书绑定二维码","Feishu registration QR code"));VStack(alignment:.leading,spacing:10){Text(t("请用飞书 / Lark 扫码","Scan with Feishu / Lark")).font(.headline);Text(t("扫码后安装器将验证机器人在线。请勿把二维码分享给他人。","The installer verifies the bot after scanning. Do not share this QR code.")).foregroundStyle(.secondary)}}
                        } else if installed {
                            Label(t("运行程序已验证","Runtime verified"),systemImage:"checkmark.shield.fill").foregroundStyle(.green)
                            Button { model.chooseProject() } label: { Label(model.project?.lastPathComponent ?? t("选择项目文件夹","Choose project folder"),systemImage:"folder") }.disabled(model.busy)
                            if let project=model.project { Text(project.path).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled).fixedSize(horizontal: false, vertical: true) }
                            Toggle(isOn: $model.confirmFullAccess) {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(t("新项目使用 Full Access", "Use Full Access for a new project"))
                                        .fixedSize(horizontal: false, vertical: true)
                                    Text(t("无需逐步审批，Codex 可按系统权限执行命令、联网并访问项目外文件。", "Codex may run commands, access the network and files outside the project within macOS permissions, without per-step approval."))
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                .fixedSize(horizontal: false, vertical: true)
                            }.disabled(model.busy)
                            Toggle(isOn: $model.consentLarkCLI) {
                                Text(t("如有需要，允许安装或升级官方 Lark CLI（需 npm）","Install or upgrade official Lark CLI if needed (requires npm)"))
                                    .fixedSize(horizontal: false, vertical: true)
                            }.disabled(model.busy)
                            if event?.reason == "previous_scan_unconfirmed" {
                                Toggle(isOn: $model.confirmNewScan) {
                                    Text(t("已确认之前扫码未保存，允许重新扫码","I checked that the previous scan was not saved; allow a new scan"))
                                        .fixedSize(horizontal: false, vertical: true)
                                }.disabled(model.busy)
                            }
                            Button(t("连接飞书","Connect Feishu / Lark")) { model.run("connect") }.buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction).disabled(model.busy || model.project == nil || !model.confirmFullAccess || (event?.reason == "previous_scan_unconfirmed" && !model.confirmNewScan))
                        } else {
                            Label(t("安装同版签名的本机运行程序","Install the matching signed runtime"), systemImage:"shippingbox").font(.headline)
                            Text(t("无需单独安装 Codex CLI（若兼容桌面版已登录）。连接飞书仍需要官方 Lark CLI。","A compatible signed-in Codex desktop app can be reused. Feishu connection still requires official Lark CLI.")).fixedSize(horizontal:false,vertical:true)
                            Button(t("开始安装","Install")) { model.run("install") }.buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction).disabled(model.busy || event?.reason != "fresh_install")
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                Divider()
                // Keep errors visible even when the consent form needs scrolling.
                if let failure=model.failure { Text(failure).foregroundStyle(.red).font(.caption).fixedSize(horizontal: false, vertical: true) }
                if let reason=event?.reason, event?.status == "blocked" && (!blockedExisting || model.connected != nil) {
                    Text(statusMessage(reason)).foregroundStyle(.orange).font(.callout).fixedSize(horizontal: false, vertical: true)
                }
                HStack {
                    if model.busy { ProgressView().controlSize(.small); Text(t("正在处理…","Working…")).foregroundStyle(.secondary); Spacer(); Button(t("取消","Cancel")) { model.cancel() } }
                    else { Spacer(); Button(t("重新检查","Check again")) { model.run("inspect") } }
                }
            }.padding(24).frame(minWidth:470,maxWidth:.infinity,maxHeight:.infinity,alignment:.topLeading)
        }.frame(minWidth:700,minHeight:470).task { if model.event == nil { model.run("inspect") } }.onDisappear { model.cancel() }
    }
    private func statusMessage(_ reason:String)->String {
        switch reason {
        case "full_access_confirmation_required": return t("新项目的 Full Access 需要明确确认。","Confirm Full Access before creating a new project.")
        case "existing_config_needs_review": return t("现有配置不是可安全恢复的同项目绑定；不会覆盖或重新扫码。","The existing configuration cannot be safely resumed; it will not be overwritten or rescanned.")
        case "npm_required": return t("尚未安装 npm。请通过官方渠道安装 Node.js，再继续。","npm was not found. Install Node.js using an official method and resume.")
        case "codex_login_required": return t("打开 Codex 或 ChatGPT 桌面 App 登录，再继续。","Open Codex or ChatGPT desktop and sign in, then resume.")
        case "codex_check_failed": return t("Codex 环境检测失败，请检查或更新桌面 App 再继续。","Codex preflight failed. Check or update the desktop app and resume.")
        case "lark_cli_required": return t("需要官方 Lark CLI。勾选上方安装或升级选项，或自行安装后再连接。","Official Lark CLI is required. Allow installation above or install it yourself, then connect again.")
        case "setup_incomplete": return t("配置或连接尚未完成。检查 Codex 登录和 Lark CLI 后继续相同项目；不会盲目重绑。","Setup not confirmed. Check Codex sign-in and Lark CLI, then resume the same project.")
        case "previous_scan_unconfirmed": return t("之前的扫码结果未确认；确认未创建机器人后再重新扫码。","Previous scan is uncertain. Check that it did not create a bot before scanning again.")
        case "existing_service_needs_review": return t("当前服务需要检查，无法安全打开授权助手。","The current service needs review before opening the permissions assistant safely.")
        case "another_installation": return t("另一安装步骤在进行中。","Another installer is running.")
        case "resume_original_project": return t("请选择之前设置的同一个项目文件夹。","Choose the original project folder to resume.")
        default: return t("当前步骤未完成，可重新检查。","This step is not complete. Check again. ") + " (\(reason))"
        }
    }
}
