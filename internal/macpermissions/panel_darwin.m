//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Security/Security.h>
#include <fcntl.h>
#include <unistd.h>

// A signed, standalone CLI has no application bundle. Mach-O carries its
// purpose strings so the LaunchAgent and the assistant have one identity.
__attribute__((section("__TEXT,__info_plist"),used))
static const char info[] =
"<plist version=\"1.0\"><dict>"
"<key>CFBundleIdentifier</key><string>com.timmyagentic.codex-on-lark</string>"
"<key>CFBundleName</key><string>Codex on Lark</string>"
"<key>CFBundleDisplayName</key><string>Codex on Lark</string>"
"<key>NSDesktopFolderUsageDescription</key><string>Open files you select for Codex tasks on your Desktop.</string>"
"<key>NSDocumentsFolderUsageDescription</key><string>Open documents you request in Codex tasks.</string>"
"<key>NSDownloadsFolderUsageDescription</key><string>Open downloads you request in Codex tasks.</string>"
"<key>NSAppleEventsUsageDescription</key><string>Control the app you select for a Codex automation task.</string>"
"<key>NSLocalNetworkUsageDescription</key><string>Connect to local services that you configure for Codex tasks.</string>"
"</dict></plist>";

int signedProduct(void) {
    SecCodeRef code = NULL;
    SecRequirementRef req = NULL;
    int valid = SecCodeCopySelf(0, &code) == errSecSuccess &&
        SecRequirementCreateWithString(CFSTR("anchor apple generic and identifier \"com.timmyagentic.codex-on-lark\" and certificate leaf[subject.OU] = \"4356B4HF9R\""), 0, &req) == errSecSuccess &&
        SecCodeCheckValidity(code, 0, req) == errSecSuccess;
    if (req) CFRelease(req);
    if (code) CFRelease(code);
    return valid;
}

int preflight(void) {
    return (AXIsProcessTrusted() ? 1 : 0) | (CGPreflightScreenCaptureAccess() ? 2 : 0);
}

static NSString *tr(NSString *en, NSString *cn, NSString *tw, NSString *ja, NSString *es) {
    NSString *l = NSLocale.preferredLanguages.firstObject;
    if ([l hasPrefix:@"zh-Hant"] || [l hasPrefix:@"zh-TW"]) return tw;
    if ([l hasPrefix:@"zh"]) return cn;
    if ([l hasPrefix:@"ja"]) return ja;
    if ([l hasPrefix:@"es"]) return es;
    return en;
}

static BOOL folder(NSSearchPathDirectory dir) {
    NSURL *url = [[NSFileManager defaultManager] URLsForDirectory:dir inDomains:NSUserDomainMask].firstObject;
    if (!url) return NO;
    // Check access only to a folder the user ticked. Do not enumerate it.
    int fd = open(url.fileSystemRepresentation, O_RDONLY | O_DIRECTORY);
    if (fd == -1) return NO;
    close(fd);
    return YES;
}

static BOOL automation(NSString *bundle) {
    if (!bundle.length || ![NSRunningApplication runningApplicationsWithBundleIdentifier:bundle].count) return NO;
    NSAppleEventDescriptor *target = [NSAppleEventDescriptor descriptorWithBundleIdentifier:bundle];
    return AEDeterminePermissionToAutomateTarget(target.aeDesc, typeWildCard, typeWildCard, true) == noErr;
}

static NSButton *option(NSStackView *stack, NSString *title) {
    NSButton *b = [NSButton checkboxWithTitle:title target:nil action:NULL];
    [stack addArrangedSubview:b];
    return b;
}

static NSStackView *column(CGFloat height) {
    NSStackView *stack = [[NSStackView alloc] initWithFrame:NSMakeRect(0,0,390,height)];
    stack.orientation = NSUserInterfaceLayoutOrientationVertical;
    stack.alignment = NSLayoutAttributeLeading;
    stack.spacing = 8;
    stack.distribution = NSStackViewDistributionGravityAreas;
    return stack;
}

int panel(void) {
    @autoreleasepool {
        if (![NSThread isMainThread]) return 0;
        CFDictionaryRef session = CGSessionCopyCurrentDictionary();
        if (!session) return 0;
        BOOL active = CFDictionaryGetValue(session, kCGSessionOnConsoleKey) == kCFBooleanTrue;
        CFRelease(session);
        if (!active) return 0;
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        [NSApp finishLaunching];
        [NSApp activateIgnoringOtherApps:YES];
        NSArray *titles = @[
          tr(@"Desktop",@"桌面",@"桌面",@"デスクトップ",@"Escritorio"),
          tr(@"Documents",@"文稿",@"文件",@"書類",@"Documentos"),
          tr(@"Downloads",@"下载",@"下載",@"ダウンロード",@"Descargas"),
          tr(@"Accessibility · control the Mac",@"辅助功能 · 操作 Mac",@"輔助使用 · 操作 Mac",@"アクセシビリティ · Mac の操作",@"Accesibilidad · controlar el Mac"),
          tr(@"Screen recording · read the screen",@"屏幕录制 · 查看屏幕",@"螢幕錄製 · 查看螢幕",@"画面収録 · 画面の読み取り",@"Grabación de pantalla · ver la pantalla"),
          tr(@"Automation · control specific apps",@"自动化 · 控制指定应用",@"自動化 · 控制指定 App",@"オートメーション · アプリの操作",@"Automatización · controlar apps")
        ];
        NSAlert *a = [NSAlert new];
        a.icon = [NSImage imageWithSystemSymbolName:@"lock.shield.fill" accessibilityDescription:nil];
        a.messageText = tr(@"Codex on Lark permissions",@"设置 Codex on Lark 权限",@"設定 Codex on Lark 權限",@"Codex on Lark の権限",@"Permisos de Codex on Lark");
        a.informativeText = tr(
            @"Chat needs none of these. Select tasks to enable. macOS asks separately for each item. You can return with codex-on-lark permissions setup.",
            @"普通聊天无需开启这些权限。勾选需要的功能，macOS 会逐项确认。以后可运行 codex-on-lark permissions setup 重新设置。",
            @"一般聊天無需開啟這些權限。勾選需要的功能，macOS 會逐項確認。稍後可執行 codex-on-lark permissions setup。",
            @"チャットには不要です。必要な機能を選択してください。macOS が個別に確認します。後から codex-on-lark permissions setup で設定できます。",
            @"El chat no requiere estos permisos. Elige las funciones y confirma cada permiso en macOS. Puedes volver con codex-on-lark permissions setup.");
        NSStackView *stack = column(158);
        NSStackView *files = [NSStackView stackViewWithViews:@[]];
        files.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        files.spacing = 16;
        [stack addArrangedSubview:files];
        NSMutableArray *buttons = [NSMutableArray array];
        for (int i=0; i<5; i++) [buttons addObject:option(i<3 ? files : stack,titles[i])];
        [stack addArrangedSubview:[NSTextField labelWithString:titles[5]]];
        NSStackView *apps = [NSStackView stackViewWithViews:@[]];
        apps.orientation = NSUserInterfaceLayoutOrientationHorizontal;
        apps.spacing = 16;
        [stack addArrangedSubview:apps];
        NSArray *ids = @[@"com.apple.finder",@"com.apple.systemevents",@"com.apple.Safari",@"com.google.Chrome"];
        for (NSString *name in @[@"Finder",@"System Events",@"Safari",@"Chrome"]) [buttons addObject:option(apps,name)];
        [stack addArrangedSubview:[NSTextField wrappingLabelWithString:tr(@"Open target apps first. Each app needs its own approval.",@"请先打开目标应用，每个应用需单独确认。",@"請先開啟目標 App，每個 App 需單獨確認。",@"先に対象アプリを開いてください。",@"Abre primero cada app que quieras controlar.")]];
        a.accessoryView = stack;
        [a addButtonWithTitle:tr(@"Continue",@"继续",@"繼續",@"続ける",@"Continuar")];
        [a addButtonWithTitle:tr(@"Later",@"稍后再说",@"稍後再說",@"後で",@"Más tarde")];
        [a addButtonWithTitle:tr(@"More settings",@"其他权限",@"其他權限",@"その他の設定",@"Otros ajustes")];
        NSModalResponse response = [a runModal];
        if (response == NSAlertThirdButtonReturn) {
            [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy"]];
        }
        if (response != NSAlertFirstButtonReturn) return 1;
        NSMutableArray *lines = [NSMutableArray array];
        NSSearchPathDirectory dirs[] = {NSDesktopDirectory,NSDocumentDirectory,NSDownloadsDirectory};
        for (NSUInteger i=0;i<buttons.count;i++) {
            NSButton *b = buttons[i];
            if (b.state != NSControlStateValueOn) continue;
            BOOL ok = NO;
            if (i<3) ok = folder(dirs[i]);
            else if (i==3) ok = AXIsProcessTrustedWithOptions((CFDictionaryRef)@{(__bridge NSString *)kAXTrustedCheckOptionPrompt:@YES});
            else if (i==4) ok = CGPreflightScreenCaptureAccess() || CGRequestScreenCaptureAccess();
            else ok = automation(ids[i-5]);
            [lines addObject:[NSString stringWithFormat:@"%@   %@",ok ? @"✓" : @"…",b.title]];
        }
        if (!lines.count) return 1;
        NSAlert *result = [NSAlert new];
        result.icon = a.icon;
        result.messageText = tr(@"Review permissions",@"检查授权结果",@"檢查授權結果",@"権限の確認",@"Revisar permisos");
        NSString *hint = tr(
          @"… means pending, denied or the app is closed. Check Privacy & Security. Other permissions appear when used. Restart the service after active tasks finish if macOS requires it.",
          @"… 表示等待确认、未允许或应用未打开。请在“隐私与安全性”中核对。局域网、App 管理等按实际任务触发。如系统要求重启，请等任务结束后再重启服务。",
          @"… 代表尚待確認、未允許或 App 未開啟。請查看「隱私權與安全性」。其他權限在使用時詢問。如需重啟服務，請等工作結束。",
          @"… は未確認、拒否、またはアプリが閉じています。プライバシーとセキュリティで確認してください。必要な場合はタスク完了後に再起動してください。",
          @"… indica pendiente, denegado o app cerrada. Revisa Privacidad y seguridad. Si hace falta, reinicia el servicio al terminar las tareas.");
        result.informativeText = [NSString stringWithFormat:@"%@\n\n%@",[lines componentsJoinedByString:@"\n"],hint];
        [result addButtonWithTitle:tr(@"Done",@"完成",@"完成",@"完了",@"Listo")];
        [result addButtonWithTitle:tr(@"Privacy & Security",@"隐私与安全性",@"隱私權與安全性",@"プライバシーとセキュリティ",@"Privacidad y seguridad")];
        if ([result runModal] == NSAlertSecondButtonReturn)
            [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:@"x-apple.systempreferences:com.apple.preference.security?Privacy"]];
        return 1;
    }
}
