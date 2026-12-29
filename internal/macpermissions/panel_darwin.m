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

const char *panelLanguage(void) {
    @autoreleasepool {
        NSString *l = NSLocale.preferredLanguages.firstObject;
        if ([l hasPrefix:@"zh-Hant"] || [l hasPrefix:@"zh-TW"] || [l hasPrefix:@"zh-HK"]) return "zh-TW";
        if ([l hasPrefix:@"zh"]) return "zh";
        if ([l hasPrefix:@"ja"]) return "ja";
        if ([l hasPrefix:@"es"]) return "es";
        return "en";
    }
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

// All screens are AppKit views in one accessory process. Keep title, file
// name and drag payload separate: a legacy installation can have a different
// file name while the same signed product owns the permissions.
static NSImage *brand(void) {
    // Codex on Lark's terminal bubble, drawn at the backing scale of the display.
    return [NSImage imageWithSize:NSMakeSize(40, 40) flipped:YES drawingHandler:^BOOL(NSRect rect) {
        NSBezierPath *bubble = [NSBezierPath bezierPathWithRoundedRect:NSMakeRect(0, 3, 40, 28) xRadius:7 yRadius:7];
        [[NSColor colorWithSRGBRed:0.07 green:0.25 blue:0.94 alpha:1] setFill];
        [bubble fill];
        [bubble removeAllPoints];
        [bubble moveToPoint:NSMakePoint(5, 28)];
        [bubble lineToPoint:NSMakePoint(3, 36)];
        [bubble lineToPoint:NSMakePoint(14, 28)];
        [bubble closePath];
        [bubble fill];
        NSBezierPath *glyph = [NSBezierPath bezierPath];
        [glyph moveToPoint:NSMakePoint(10, 12)];
        [glyph lineToPoint:NSMakePoint(17, 17)];
        [glyph lineToPoint:NSMakePoint(10, 22)];
        [glyph moveToPoint:NSMakePoint(20, 22)];
        [glyph lineToPoint:NSMakePoint(30, 22)];
        glyph.lineWidth = 2.6;
        [NSColor.whiteColor setStroke];
        [glyph stroke];
        return YES;
    }];
}

static NSColor *ink(CGFloat alpha) { return [NSColor.labelColor colorWithAlphaComponent:alpha]; }
static NSColor *surface(void) {
    return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
        BOOL dark = [[appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]] isEqual:NSAppearanceNameDarkAqua];
        return [NSColor colorWithWhite:dark ? 0.12 : 1 alpha:1];
    }];
}

static NSImage *symbol(NSString *name, CGFloat size) {
    NSImageSymbolConfiguration *config = [NSImageSymbolConfiguration configurationWithPointSize:size weight:NSFontWeightRegular];
    return [[NSImage imageWithSystemSymbolName:name accessibilityDescription:nil] imageWithSymbolConfiguration:config];
}

static NSImageView *icon(NSView *parent, NSImage *image, NSRect frame) {
    NSImageView *view = [NSImageView imageViewWithImage:image];
    view.imageScaling = NSImageScaleProportionallyUpOrDown;
    view.frame = frame;
    [parent addSubview:view];
    return view;
}

static NSTextField *label(NSView *parent, NSString *text, NSRect frame, CGFloat size, CGFloat weight, NSColor *color) {
    NSTextField *field = [NSTextField wrappingLabelWithString:text];
    field.font = [NSFont systemFontOfSize:size weight:weight];
    field.textColor = color;
    field.selectable = NO;
    field.frame = frame;
    [parent addSubview:field];
    return field;
}

@interface LarkPage : NSView
@end
@implementation LarkPage
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)rect {
    [surface() setFill];
    NSRectFill(rect);
}
@end

typedef NS_ENUM(NSInteger, LarkStyle) { Plain, Outline, Primary };
@interface LarkButton : NSButton
@property LarkStyle style;
@end

@implementation LarkButton
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:self.enabled ? NSCursor.pointingHandCursor : NSCursor.arrowCursor];
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)drawRect:(NSRect)rect {
    BOOL primary = self.style == Primary;
    CGFloat h = NSHeight(self.bounds);
    NSBezierPath *path = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(self.bounds, 0.5, 0.5)
                                                      xRadius:h/2 yRadius:h/2];
    if (primary || self.highlighted) {
        [ink(primary ? (!self.enabled ? 0.22 : self.highlighted ? 0.7 : 0.94) : 0.07) setFill];
        [path fill];
    }
    if (self.style == Outline) {
        [ink(NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast ? 0.5 : 0.16) setStroke];
        [path stroke];
    }
    NSColor *color = primary ? surface() : ink(self.style == Plain ? 0.67 : 0.93);
    NSDictionary *attrs = @{NSFontAttributeName:self.font, NSForegroundColorAttributeName:color};
    NSSize size = [self.title sizeWithAttributes:attrs];
    [self.title drawAtPoint:NSMakePoint(round((NSWidth(self.bounds)-size.width)/2), round((h-size.height)/2)) withAttributes:attrs];
}
@end

// The entire strip is a single first-click drag source even while System
// Settings is frontmost. The public file URL is the actual running executable.
@interface LarkDragStrip : NSView <NSDraggingSource>
@property(retain) NSURL *file;
@property(assign) id target;
@property NSPoint start;
@property BOOL trackingPress;
@property BOOL hovering;
@end

@implementation LarkDragStrip
- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (BOOL)mouseDownCanMoveWindow { return NO; }
- (NSView *)hitTest:(NSPoint)point { return [super hitTest:point] ? self : nil; }
- (void)resetCursorRects { [self addCursorRect:self.bounds cursor:NSCursor.openHandCursor]; }
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *area in [[self.trackingAreas copy] autorelease]) {
        if (area.owner == self) [self removeTrackingArea:area];
    }
    [self addTrackingArea:[[[NSTrackingArea alloc] initWithRect:NSZeroRect
        options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect
        owner:self userInfo:nil] autorelease]];
}
- (void)mouseEntered:(NSEvent *)event { self.hovering = YES; self.needsDisplay = YES; }
- (void)mouseExited:(NSEvent *)event { self.hovering = NO; self.needsDisplay = YES; }
- (void)drawRect:(NSRect)rect {
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(self.bounds, 0.5, 0.5) xRadius:14 yRadius:14];
    [surface() setFill];
    [shape fill];
    [ink(self.trackingPress ? 0.12 : self.hovering ? 0.065 : 0.038) setFill];
    [shape fill];
    [ink(self.hovering ? 0.32 : 0.10) setStroke];
    [shape stroke];
    [ink(0.42) setFill];
    for (int y=-1; y<=1; y++) for (int x=0; x<2; x++) {
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(NSMaxX(self.bounds)-27+5*x,NSMidY(self.bounds)-1.4+5*y,2.8,2.8)] fill];
    }
}
- (void)mouseDown:(NSEvent *)event {
    self.start = event.locationInWindow;
    [NSCursor.closedHandCursor set];
    self.trackingPress = YES;
    [self setNeedsDisplay:YES];
}
- (void)mouseUp:(NSEvent *)event {
    [NSCursor.openHandCursor set];
    self.trackingPress = NO;
    [self setNeedsDisplay:YES];
}
- (NSDragOperation)draggingSession:(NSDraggingSession *)session sourceOperationMaskForDraggingContext:(NSDraggingContext)context {
    return context == NSDraggingContextOutsideApplication ? NSDragOperationCopy | NSDragOperationLink | NSDragOperationGeneric : NSDragOperationNone;
}
- (NSDraggingItem *)dragItem {
    return [[[NSDraggingItem alloc] initWithPasteboardWriter:self.file] autorelease];
}
- (void)mouseDragged:(NSEvent *)event {
    NSPoint p = event.locationInWindow;
    if (!self.trackingPress || hypot(p.x-self.start.x,p.y-self.start.y) < 4) return;
    self.trackingPress = NO;
    self.needsDisplay = YES;
    if (!self.file.isFileURL || ![NSFileManager.defaultManager isExecutableFileAtPath:self.file.path]) {
        [NSApp sendAction:@selector(unavailable:) to:self.target from:self];
        return;
    }
    NSBitmapImageRep *rep = [self bitmapImageRepForCachingDisplayInRect:self.bounds];
    [self cacheDisplayInRect:self.bounds toBitmapImageRep:rep];
    NSImage *preview = [[[NSImage alloc] initWithSize:self.bounds.size] autorelease];
    [preview addRepresentation:rep];
    NSDraggingItem *item = [self dragItem];
    [item setDraggingFrame:self.bounds contents:preview];
    NSDraggingSession *session = [self beginDraggingSessionWithItems:@[item] event:event source:self];
    session.animatesToStartingPositionsOnCancelOrFail = YES;
}
- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)point operation:(NSDragOperation)operation {
    // A successful drop can still be followed by a declined macOS prompt.
    // Keep the source alive until AppKit has torn down the drag session.
    [self.target performSelector:@selector(didDrop:) withObject:@(operation) afterDelay:0];
}
- (BOOL)accessibilityPerformPress {
    return [NSApp sendAction:@selector(alternative:) to:self.target from:self];
}
- (void)dealloc { [_file release]; [super dealloc]; }
@end

typedef NS_ENUM(NSInteger, LarkStep) { Overview, Access, Screen, Folders, Apps };
static NSString *pane(LarkStep step) {
    switch (step) {
        case Access: return @"Privacy_Accessibility";
        case Screen: return @"Privacy_ScreenCapture";
        case Folders: return @"Privacy_FilesAndFolders";
        case Apps: return @"Privacy_Automation";
        default: return @"Privacy";
    }
}

@interface LarkAssistant : NSObject <NSWindowDelegate> {
    NSDictionary *copy;
    NSURL *executable;
    NSPanel *panel;
    LarkPage *page;
    NSTextField *pageHint;
    LarkStep step;
    NSInteger observed;
    NSMutableIndexSet *allowed, *attempted, *closedApps;
    BOOL help, checked, failed;
}
- (instancetype)initWithURL:(NSURL *)url labels:(NSDictionary *)labels;
- (void)overview:(id)sender;
@end

@implementation LarkAssistant
- (instancetype)initWithURL:(NSURL *)url labels:(NSDictionary *)labels {
    if ((self = [super init])) {
        copy = [labels copy];
        executable = [url.URLByResolvingSymlinksInPath retain];
        allowed = [NSMutableIndexSet new];
        attempted = [NSMutableIndexSet new];
        closedApps = [NSMutableIndexSet new];
        panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0,0,504,486)
            styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskFullSizeContentView
            backing:NSBackingStoreBuffered defer:NO];
        panel.delegate = self;
        panel.releasedWhenClosed = NO;
        panel.titlebarAppearsTransparent = YES;
        panel.titleVisibility = NSWindowTitleHidden;
        panel.title = @"Codex on Lark";
        panel.backgroundColor = surface();
        panel.hidesOnDeactivate = NO;
        panel.movableByWindowBackground = YES;
        panel.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenAuxiliary;
        [panel center];
    }
    return self;
}

- (void)dealloc {
    panel.delegate = nil;
    [panel release];
    [copy release];
    [executable release];
    [allowed release];
    [attempted release];
    [closedApps release];
    [super dealloc];
}
- (NSInteger)status { return preflight(); }

- (void)beginPage:(LarkStep)next width:(CGFloat)width height:(CGFloat)height {
    NSRect safe = (panel.screen ?: NSScreen.mainScreen).visibleFrame;
    NSRect frame = NSMakeRect(NSMidX(panel.frame)-width/2, NSMidY(panel.frame)-height/2, width, height);
    BOOL compact = next == Access || next == Screen;
    if (compact && step != Access && step != Screen) {
        frame.origin = NSMakePoint(NSMinX(safe)+18,NSMidY(safe)-height/2);
    } else if (next == Overview && (step == Access || step == Screen)) {
        frame.origin = NSMakePoint(NSMidX(safe)-width/2,NSMidY(safe)-height/2);
    }
    frame.origin.x = round(MAX(NSMinX(safe),MIN(frame.origin.x, NSMaxX(safe)-width)));
    frame.origin.y = round(MAX(NSMinY(safe),MIN(frame.origin.y, NSMaxY(safe)-height)));
    step = next;
    panel.level = compact ? NSFloatingWindowLevel : NSNormalWindowLevel;
    [panel setFrame:frame display:NO];
    pageHint = nil;
    page = [[[LarkPage alloc] initWithFrame:NSMakeRect(0,0,width,height)] autorelease];
    panel.contentView = page;
}

- (LarkButton *)button:(NSString *)key style:(LarkStyle)style x:(CGFloat)x y:(CGFloat)y action:(SEL)action {
    LarkButton *b = [[[LarkButton alloc] init] autorelease];
    NSString *title = copy[key];
    if ([key isEqual:@"Back"]) title = [@"‹  " stringByAppendingString:title];
    if ([key isEqual:@"Open"] || [key isEqual:@"More"]) title = [title stringByAppendingString:@"  ↗"];
    b.title = title;
    b.accessibilityLabel = copy[key];
    b.style = style;
    b.bordered = NO;
    b.target = self;
    b.action = action;
    if ([key isEqual:@"Back"] || [key isEqual:@"Later"] || ([key isEqual:@"Done"] && step==Overview))
        b.keyEquivalent = @"\033";
    b.font = [NSFont systemFontOfSize:13 weight:style == Plain ? NSFontWeightRegular : NSFontWeightMedium];
    CGFloat width = ceil([b.title sizeWithAttributes:@{NSFontAttributeName:b.font}].width);
    width += style == Plain ? 8 : style == Primary ? 32 : 25;
    b.frame = NSMakeRect(x<0 ? NSWidth(page.bounds)+x-width : x, y, width, style == Outline ? 30 : 34);
    [page addSubview:b];
    return b;
}

- (void)divider:(CGFloat)y inset:(CGFloat)inset {
    NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(inset,y,NSWidth(page.bounds)-inset-32,1)] autorelease];
    line.boxType = NSBoxSeparator;
    [page addSubview:line];
}

- (void)overview:(id)sender {
    observed = [self status];
    [self beginPage:Overview width:504 height:508];
    NSString *name = executable.lastPathComponent;
    BOOL legacy = [name isEqual:@"cc-connect-next"];
    [self button:@"More" style:Plain x:-28 y:31 action:@selector(openSettings:)];
    icon(page,brand(),NSMakeRect(32,37,23,23));
    label(page,@"Codex on Lark",NSMakeRect(62,39,280,22),14,NSFontWeightMedium,ink(0.84));
    label(page,copy[@"Title"],NSMakeRect(30,75,448,34),24,NSFontWeightSemibold,NSColor.labelColor);
    pageHint = label(page,copy[legacy ? @"LegacyIntro" : @"Intro"],NSMakeRect(31,112,446,40),13,NSFontWeightRegular,ink(0.66));

    NSArray *names = @[@"Access",@"Screen",@"Folders",@"Apps"];
    NSArray *symbols = @[@"cursorarrow.click.2",@"rectangle.dashed.badge.record",@"folder",@"macwindow.on.rectangle"];
    for (NSInteger i=0; i<4; i++) {
        CGFloat y = 155 + i*66;
        if (i) [self divider:y inset:70];
        NSImage *image = symbol(symbols[i],18) ?: symbol(i==1 ? @"display" : @"gearshape",18);
        NSImageView *glyph = icon(page,image,NSMakeRect(33,y+21,23,23));
        glyph.contentTintColor = ink(0.82);
        NSString *key = names[i];
        label(page,copy[key],NSMakeRect(70,y+12,277,22),14,NSFontWeightMedium,NSColor.labelColor);
        label(page,copy[[key stringByAppendingString:@"Hint"]],NSMakeRect(70,y+34,284,31),12,NSFontWeightRegular,ink(0.60));
        if (i<2 && (observed & (1<<i))) {
            NSTextField *done = label(page,copy[@"Granted"],NSMakeRect(365,y+24,107,22),13,NSFontWeightMedium,NSColor.systemGreenColor);
            done.alignment = NSTextAlignmentRight;
        } else {
            LarkButton *b = [self button:i<2 ? @"Setup" : @"Choose" style:Outline x:-32 y:y+18 action:@selector(selectStep:)];
            b.tag = i+1;
            b.accessibilityLabel = [NSString stringWithFormat:@"%@ %@",b.title,copy[key]];
        }
    }
    [self divider:429 inset:32];
    // Never present an arbitrary filename as a command to paste into a shell.
    if (legacy || [name isEqual:@"codex-on-lark"]) {
        label(page,copy[@"Reopen"],NSMakeRect(31,446,295,18),12,NSFontWeightRegular,ink(0.64));
        NSTextField *command = label(page,[name stringByAppendingString:@" permissions setup"],
            NSMakeRect(31,467,302,21),12,NSFontWeightRegular,ink(0.88));
        command.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
        command.selectable = YES;
    }
    [self button:observed || allowed.count ? @"Done" : @"Later" style:Primary x:-32 y:452 action:@selector(finish:)];
}

- (void)selectStep:(NSButton *)sender {
    help = checked = failed = NO;
    LarkStep next = sender.tag;
    if (next == Access || next == Screen) {
        [self guide:next];
        if (!(observed & next)) [self openSettings:nil];
    } else {
        [self choices:next];
    }
}

- (BOOL)openPane:(LarkStep)target {
    NSString *url = [@"x-apple.systempreferences:com.apple.preference.security?" stringByAppendingString:pane(target)];
    return [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:url]];
}

- (void)openSettings:(id)sender {
    BOOL wasFailed = failed;
    failed = ![self openPane:step];
    if (step==Access || step==Screen) {
        if (failed != wasFailed) [self guide:step];
    } else {
        // Preserve checked items while explaining a failed Settings handoff.
        NSString *key = step==Folders ? @"FolderHelp" : @"AppHelp";
        if (step==Overview) key = [executable.lastPathComponent isEqual:@"cc-connect-next"] ? @"LegacyIntro" : @"Intro";
        pageHint.stringValue = copy[failed ? @"Failed" : key];
    }
}

- (void)guide:(LarkStep)target {
    observed = [self status];
    BOOL granted = (observed & target) != 0;
    NSString *hint = granted ? @"AllowedDetail" : failed ? @"Failed" : help ? @"Fallback" : target == Access ? @"DragAccess" : @"DragScreen";
    BOOL pending = checked && !granted && !help && !failed;
    CGFloat height = granted ? 206 : pending ? 345 : 286;
    [self beginPage:target width:384 height:height];
    [self button:@"Back" style:Plain x:19 y:28 action:@selector(overview:)];
    if (!granted) [self button:@"Open" style:Plain x:-20 y:28 action:@selector(openSettings:)];
    label(page,copy[target==Access ? @"Access":@"Screen"],NSMakeRect(22,66,340,30),20,NSFontWeightSemibold,NSColor.labelColor);
    label(page,copy[hint],NSMakeRect(23,99,338,54),13,NSFontWeightRegular,ink(0.68));
    if (granted) {
        NSImageView *check = icon(page,symbol(@"checkmark.circle.fill",20),NSMakeRect(333,68,23,23));
        check.contentTintColor = NSColor.systemGreenColor;
        // One grant can be all the user needs. Back always returns to the list.
        [self button:@"Done" style:Primary x:-24 y:148 action:@selector(finish:)];
        return;
    }
    if (help) {
        [self button:@"Reveal" style:Outline x:24 y:168 action:@selector(reveal:)];
        [self button:@"Prompt" style:Outline x:-24 y:168 action:@selector(request:)];
    } else {
        LarkDragStrip *strip = [[[LarkDragStrip alloc] initWithFrame:NSMakeRect(24,150,336,66)] autorelease];
        strip.file = executable;
        strip.target = self;
        strip.accessibilityElement = YES;
        strip.accessibilityRole = NSAccessibilityButtonRole;
        strip.accessibilityLabel = [NSString stringWithFormat:@"Codex on Lark, %@, %@", executable.lastPathComponent, copy[@"Drag"]];
        strip.toolTip = executable.path;
        icon(strip,brand(),NSMakeRect(16,15,36,36));
        NSTextField *filename = label(strip,executable.lastPathComponent,NSMakeRect(66,13,222,21),14,NSFontWeightSemibold,NSColor.labelColor);
        filename.maximumNumberOfLines = 1;
        filename.lineBreakMode = NSLineBreakByTruncatingMiddle;
        label(strip,copy[@"Drag"],NSMakeRect(66,35,230,20),12,NSFontWeightRegular,ink(0.66));
        [page addSubview:strip];
    }
    if (pending) label(page,copy[@"Pending"],NSMakeRect(23,235,338,55),12,NSFontWeightRegular,ink(0.66));
    CGFloat y = height-53;
    if (!help) [self button:@"Alternative" style:Plain x:19 y:y action:@selector(alternative:)];
    [self button:@"Check" style:Primary x:-24 y:y action:@selector(check:)];
}

- (void)alternative:(id)sender {
    help = YES;
    failed = NO;
    [self guide:step];
}
- (void)unavailable:(id)sender { [self alternative:sender]; }
- (void)reveal:(id)sender {
    [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[executable]];
}
- (void)request:(id)sender {
    if (step==Access) AXIsProcessTrustedWithOptions((CFDictionaryRef)@{(NSString *)kAXTrustedCheckOptionPrompt:@YES});
    if (step==Screen) CGRequestScreenCaptureAccess();
    [self check:nil];
}
- (void)check:(id)sender {
    if (step!=Access && step!=Screen) return;
    checked = YES;
    help = failed = NO;
    [self guide:step];
}
- (void)didDrop:(NSNumber *)operation {
    if (operation.integerValue != NSDragOperationNone) [self check:nil];
}
- (void)windowDidBecomeKey:(NSNotification *)note {
    if (step==Folders || step==Apps || observed == [self status]) return;
    if (step==Overview) [self overview:nil];
    else [self guide:step];
}

- (void)choices:(LarkStep)target {
    BOOL apps = target == Apps;
    [self beginPage:target width:460 height:apps ? 426 : 370];
    [self button:@"Back" style:Plain x:24 y:28 action:@selector(overview:)];
    label(page,copy[apps ? @"Apps":@"Folders"],NSMakeRect(27,72,408,32),21,NSFontWeightSemibold,NSColor.labelColor);
    pageHint = label(page,copy[apps ? @"AppHelp":@"FolderHelp"],NSMakeRect(27,106,402,44),13,NSFontWeightRegular,ink(0.65));
    NSArray *titles = apps ? @[@"Finder",@"System Events",@"Safari",@"Chrome"] : @[copy[@"Desktop"],copy[@"Documents"],copy[@"Downloads"]];
    for (NSInteger i=0; i<titles.count; i++) {
        NSInteger index = apps ? i+3 : i;
        BOOL ok = [allowed containsIndex:index];
        CGFloat y = 146+i*55;
        if (i) [self divider:y inset:28];
        NSButton *b = [NSButton checkboxWithTitle:titles[i] target:self action:@selector(toggle:)];
        b.tag = index;
        b.frame = NSMakeRect(28,y+14,216,27);
        b.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        b.state = ok ? NSControlStateValueOn : NSControlStateValueOff;
        b.enabled = !ok;
        [page addSubview:b];
        if ([attempted containsIndex:index]) {
            NSString *key = ok ? @"Granted" : [closedApps containsIndex:index] ? @"NotRunning" : @"Unconfirmed";
            NSTextField *state = label(page,copy[key],NSMakeRect(250,y+18,180,24),13,NSFontWeightRegular,ok ? NSColor.systemGreenColor : ink(0.65));
            state.alignment = NSTextAlignmentRight;
        }
    }
    CGFloat y = NSHeight(page.bounds)-54;
    [self button:@"Open" style:Plain x:24 y:y action:@selector(openSettings:)];
    [self button:@"Allow" style:Primary x:-28 y:y action:@selector(submit:)];
    [self toggle:nil];
}
- (NSIndexSet *)selection {
    NSMutableIndexSet *selected = [NSMutableIndexSet indexSet];
    for (NSButton *b in page.subviews) {
        if ([b isKindOfClass:NSButton.class] && b.action==@selector(toggle:) && b.enabled && b.state==NSControlStateValueOn)
            [selected addIndex:b.tag];
    }
    return selected;
}
- (void)toggle:(id)sender {
    LarkButton *submit = page.subviews.lastObject;
    BOOL selected = self.selection.count != 0;
    NSRange range = step==Apps ? NSMakeRange(3,4) : NSMakeRange(0,3);
    BOOL done = !selected && [allowed intersectsIndexesInRange:range];
    submit.title = copy[done ? @"Done" : @"Allow"];
    submit.accessibilityLabel = submit.title;
    CGFloat width = ceil([submit.title sizeWithAttributes:@{NSFontAttributeName:submit.font}].width) + 32;
    submit.frame = NSMakeRect(NSWidth(page.bounds)-28-width, NSMinY(submit.frame), width, 34);
    submit.action = done ? @selector(finish:) : @selector(submit:);
    submit.enabled = selected || done;
}
- (void)submit:(NSButton *)sender {
    NSIndexSet *selected = self.selection;
    sender.enabled = NO;
    NSArray *apps = @[@"com.apple.finder",@"com.apple.systemevents",@"com.apple.Safari",@"com.google.Chrome"];
    NSSearchPathDirectory dirs[] = {NSDesktopDirectory,NSDocumentDirectory,NSDownloadsDirectory};
    for (NSUInteger i=selected.firstIndex; i!=NSNotFound; i=[selected indexGreaterThanIndex:i]) {
        [attempted addIndex:i];
        [closedApps removeIndex:i];
        if (i>=3 && ![NSRunningApplication runningApplicationsWithBundleIdentifier:apps[i-3]].count) {
            [closedApps addIndex:i];
        } else if (i<3 ? folder(dirs[i]) : automation(apps[i-3])) {
            [allowed addIndex:i];
        }
    }
    [self choices:step];
}
- (void)finish:(id)sender { [panel close]; }
- (void)windowWillClose:(NSNotification *)note { [NSApp stop:nil]; }
- (void)run {
    [self overview:nil];
    [panel makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
    [NSApp run];
}
@end

int panel(const char *path, const char *labels) {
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
        NSData *data = [NSData dataWithBytes:labels length:strlen(labels)];
        NSDictionary *strings = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
        NSURL *file = [NSURL fileURLWithFileSystemRepresentation:path isDirectory:NO relativeToURL:nil];
        if (!strings.count || !file) return 0;
        LarkAssistant *assistant = [[LarkAssistant alloc] initWithURL:file labels:strings];
        [assistant run];
        [assistant release];
        return 1;
    }
}
