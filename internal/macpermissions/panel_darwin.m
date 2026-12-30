//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Security/Security.h>
#include <errno.h>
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

// A directory open checks current access, not a permanent grant. Only perform
// it on explicit submission. A failed open need not mean the user said no.
typedef NS_ENUM(NSInteger, ChoiceResult) { Unchecked, Available, Blocked, NotRunning, Unconfirmed };

// All screens are AppKit views in one accessory process. Keep title, file
// name and drag payload separate: a legacy installation can have a different
// file name while the same signed product owns the permissions.
static BOOL isDark(NSAppearance *appearance) {
    return [[appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua,NSAppearanceNameDarkAqua]] isEqual:NSAppearanceNameDarkAqua];
}

// Resolve at draw time. Applying alpha to labelColor while building a view
// can freeze a light-mode color in an accessory process without a key window.
static NSColor *ink(CGFloat alpha) {
    return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
        CGFloat opacity = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldIncreaseContrast && alpha>=0.5 ? 1 : alpha;
        return [NSColor colorWithWhite:isDark(appearance) ? 1 : 0 alpha:opacity];
    }];
}

static NSColor *success(void) {
    return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
        return isDark(appearance) ? [NSColor colorWithSRGBRed:0.37 green:0.85 blue:0.56 alpha:1]
                                  : [NSColor colorWithSRGBRed:0.04 green:0.44 blue:0.24 alpha:1];
    }];
}

static NSColor *surface(void) {
    return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
        return [NSColor colorWithWhite:isDark(appearance) ? 0.12 : 1 alpha:1];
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

// The guide can take keyboard focus without activating the CLI over Settings.
@interface LarkGuidePanel : NSPanel
@end
@implementation LarkGuidePanel
- (BOOL)canBecomeKeyWindow { return YES; }
@end

@interface LarkPage : NSView
@property(assign) id guideTarget;
@end
@implementation LarkPage
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)rect {
    [surface() setFill];
    if (self.guideTarget) {
        [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:17 yRadius:17] fill];
    } else {
        NSRectFill(rect);
    }
}
- (BOOL)performKeyEquivalent:(NSEvent *)event {
    if ([super performKeyEquivalent:event]) return YES;
    if (!self.guideTarget) return NO;
    NSString *key = event.charactersIgnoringModifiers;
    NSEventModifierFlags mods = event.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagOption |
        NSEventModifierFlagControl | NSEventModifierFlagShift);
    SEL action = NULL;
    if (!mods && [key isEqual:@"\033"]) action = @selector(overview:);
    if (!mods && [key isEqual:@"\r"]) action = @selector(check:);
    if (mods==NSEventModifierFlagCommand && self.menu) {
        if ([key isEqual:@"/"]) action = @selector(showProgramMenu:);
        if ([self.menu performKeyEquivalent:event]) return YES;
    }
    if (mods==NSEventModifierFlagCommand && [key isEqual:@"w"]) action = @selector(finish:);
    return action && [NSApp sendAction:action to:self.guideTarget from:self];
}
@end

static CGFloat textWidth(NSString *text, NSFont *font) {
    return ceil([text sizeWithAttributes:@{NSFontAttributeName:font}].width);
}

static CGFloat messageHeight(NSString *text, CGFloat width, NSFont *font, NSTextAlignment alignment) {
    NSTextField *field = [NSTextField wrappingLabelWithString:text];
    field.font = font;
    field.alignment = alignment;
    return ceil([field.cell cellSizeForBounds:NSMakeRect(0,0,width,1000)].height);
}

static void filename(NSView *view, NSString *name, NSRect frame) {
    NSTextField *field = label(view,name,frame,15,NSFontWeightSemibold,NSColor.labelColor);
    field.maximumNumberOfLines = 1;
    field.lineBreakMode = NSLineBreakByTruncatingMiddle;
    field.alignment = NSTextAlignmentCenter;
    field.toolTip = name;
}

@interface LarkPlate : NSView
@property BOOL accent;
@end
@implementation LarkPlate
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)rect {
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:11 yRadius:11];
    [(self.accent ? [NSColor.controlAccentColor colorWithAlphaComponent:0.11] : ink(0.045)) setFill];
    [shape fill];
}
@end

typedef NS_ENUM(NSInteger, LarkStyle) { Plain, Outline, Primary, Row, Link };
@interface LarkButton : NSButton
@property LarkStyle style;
@end

@implementation LarkButton
- (BOOL)isFlipped { return YES; }
- (BOOL)acceptsFirstResponder { return self.enabled; }
- (NSView *)hitTest:(NSPoint)p { return [super hitTest:p] ? self : nil; }
- (NSRect)focusRingMaskBounds { return self.bounds; }
- (void)drawFocusRingMask {
    CGFloat r = self.style==Row ? 10 : NSHeight(self.bounds)/2;
    [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:r yRadius:r] fill];
}
- (void)resetCursorRects {
    [self addCursorRect:self.bounds cursor:self.enabled ? NSCursor.pointingHandCursor : NSCursor.arrowCursor];
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event { return YES; }
- (void)drawRect:(NSRect)rect {
    if (self.style == Row) {
        if (self.highlighted) {
            [ink(0.07) setFill];
            [self drawFocusRingMask];
        }
        return;
    }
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
    if (self.style==Link) color = NSColor.linkColor;
    if (!self.enabled) color = ink(0.46);
    NSDictionary *attrs = @{NSFontAttributeName:self.font, NSForegroundColorAttributeName:color};
    NSSize size = [self.title sizeWithAttributes:attrs];
    CGFloat x = round((NSWidth(self.bounds)-size.width)/2);
    [self.title drawAtPoint:NSMakePoint(x,round((h-size.height)/2)) withAttributes:attrs];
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
    if (!self.trackingPress && !self.hovering) return;
    [[NSColor.controlAccentColor colorWithAlphaComponent:self.trackingPress ? 0.12 : 0.05] setFill];
    [[NSBezierPath bezierPathWithRoundedRect:self.bounds xRadius:12 yRadius:12] fill];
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
    // Keep the drag image small enough to see the target row underneath.
    NSPoint mouse = [self convertPoint:p fromView:nil];
    NSDraggingItem *item = [self dragItem];
    [item setDraggingFrame:NSMakeRect(mouse.x-20,mouse.y-20,40,40) contents:NSApp.applicationIconImage];
    NSDraggingSession *session = [self beginDraggingSessionWithItems:@[item] event:event source:self];
    session.animatesToStartingPositionsOnCancelOrFail = YES;
}
- (void)draggingSession:(NSDraggingSession *)session willBeginAtPoint:(NSPoint)point {
    [NSApp sendAction:@selector(beginDrag:) to:self.target from:self];
}
- (void)draggingSession:(NSDraggingSession *)session endedAtPoint:(NSPoint)point operation:(NSDragOperation)operation {
    // A successful drop can still be followed by a declined macOS prompt.
    // Keep the source alive until AppKit has torn down the drag session.
    self.window.alphaValue = 1;
    self.window.ignoresMouseEvents = NO;
    [self.target performSelector:@selector(didDrop:) withObject:@(operation) afterDelay:0];
}
- (BOOL)accessibilityPerformPress {
    return [NSApp sendAction:@selector(showProgramMenu:) to:self.target from:self];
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

// Window bounds are for placement only. They reveal neither list membership
// nor the position of a control. No AX inspection, screenshots or TCC reads.
static NSRect settingsBounds(pid_t pid) {
    if (pid<=0 || !NSScreen.screens.count) return NSZeroRect;
    CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
    NSRect bounds = NSZeroRect;
    for (NSDictionary *window in (NSArray *)windows) {
        if ([window[(NSString *)kCGWindowOwnerPID] intValue] != pid ||
            [window[(NSString *)kCGWindowLayer] intValue] != 0) continue;
        CGRect rect;
        NSDictionary *geometry = window[(NSString *)kCGWindowBounds];
        if (geometry && CGRectMakeWithDictionaryRepresentation((CFDictionaryRef)geometry, &rect)) {
            rect.origin.y = NSMaxY(NSScreen.screens.firstObject.frame) - CGRectGetMaxY(rect);
            bounds = NSUnionRect(bounds, rect);
        }
    }
    if (windows) CFRelease(windows);
    return bounds;
}

static NSRect fitFrame(NSRect frame, NSRect safe) {
    frame.origin.x = round(MAX(NSMinX(safe),MIN(frame.origin.x, NSMaxX(safe)-NSWidth(frame))));
    frame.origin.y = round(MAX(NSMinY(safe),MIN(frame.origin.y, NSMaxY(safe)-NSHeight(frame))));
    return frame;
}

static NSRect besideSettings(NSRect frame, NSRect safe, NSRect settings) {
    if (NSIsEmptyRect(settings) || !NSIntersectsRect(settings,safe)) return fitFrame(frame,safe);
    // Window bounds tell us where there is free space, never which row is visible.
    const CGFloat gap = 12;
    CGFloat y = NSMaxY(settings)-100-NSHeight(frame);
    CGFloat x = NSMaxX(settings)-NSWidth(frame);
    NSPoint origins[] = {
        NSMakePoint(NSMaxX(settings)+gap,y),
        NSMakePoint(NSMinX(settings)-gap-NSWidth(frame),y),
        NSMakePoint(x,NSMinY(settings)-gap-NSHeight(frame)),
        NSMakePoint(x,NSMaxY(settings)+gap)
    };
    for (NSUInteger i=0; i<4; i++) {
        frame.origin = origins[i];
        NSRect candidate = fitFrame(frame,safe);
        if (!NSIntersectsRect(candidate,settings)) return candidate;
    }
    // Leave the largest exposed edge reachable behind Settings on narrow screens.
    BOOL left = NSMinX(settings)-NSMinX(safe) >= NSMaxX(safe)-NSMaxX(settings);
    frame.origin = NSMakePoint(left ? NSMinX(safe) : NSMaxX(safe)-NSWidth(frame), y);
    return fitFrame(frame,safe);
}

static NSScreen *settingsScreen(NSRect settings, NSScreen *fallback) {
    CGFloat area = 0;
    for (NSScreen *screen in NSScreen.screens) {
        NSRect piece = NSIntersectionRect(screen.frame,settings);
        CGFloat overlap = NSWidth(piece)*NSHeight(piece);
        if (overlap>area) { fallback = screen; area = overlap; }
    }
    return fallback;
}

static BOOL isGuide(LarkStep s) { return s==Access || s==Screen; }
static NSRange choiceRange(LarkStep s) { return s==Apps ? NSMakeRange(3,4) : NSMakeRange(0,3); }

@interface LarkAssistant : NSObject <NSWindowDelegate> {
    NSDictionary *copy;
    NSURL *executable;
    NSPanel *panel, *mainPanel, *guidePanel;
    LarkPage *page;
    NSTextField *pageHint;
    LarkStep step;
    NSInteger observed;
    AXObserverRef geometryObserver;
    pid_t observedSettingsPID;
    NSString *notice;
    BOOL failed, userMoved, dragging, recheckChoices;
    NSMutableIndexSet *chosen, *batch;
    ChoiceResult results[7];
    NSUInteger batchSize;
    LarkButton *submit;
}
- (instancetype)initWithURL:(NSURL *)url labels:(NSDictionary *)labels;
- (void)overview:(id)sender;
- (void)guide:(LarkStep)target;
- (void)choices:(LarkStep)target;
- (void)placeGuide;
@end

static void settingsMoved(AXObserverRef observer, AXUIElementRef window, CFStringRef notification, void *context) {
    [(LarkAssistant *)context placeGuide];
}

@implementation LarkAssistant
- (instancetype)initWithURL:(NSURL *)url labels:(NSDictionary *)labels {
    if ((self = [super init])) {
        copy = [labels copy];
        executable = [url.URLByResolvingSymlinksInPath retain];
        chosen = [NSMutableIndexSet new];
        panel = [[NSPanel alloc] initWithContentRect:NSMakeRect(0,0,496,450)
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
        mainPanel = panel;
        guidePanel = [[LarkGuidePanel alloc] initWithContentRect:NSMakeRect(0,0,232,240)
            styleMask:NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
        guidePanel.delegate = self;
        guidePanel.releasedWhenClosed = NO;
        guidePanel.floatingPanel = YES;
        guidePanel.hidesOnDeactivate = NO;
        guidePanel.movableByWindowBackground = YES;
        guidePanel.collectionBehavior = panel.collectionBehavior;
        guidePanel.opaque = NO;
        guidePanel.backgroundColor = NSColor.clearColor;
        guidePanel.hasShadow = YES;
    }
    return self;
}

- (void)dealloc {
    [self stopPlacement];
    mainPanel.delegate = guidePanel.delegate = nil;
    [mainPanel release];
    [guidePanel release];
    [copy release];
    [executable release];
    [chosen release];
    [batch release];
    [super dealloc];
}
- (NSInteger)status { return preflight(); }
- (NSInteger)version { return NSProcessInfo.processInfo.operatingSystemVersion.majorVersion; }
- (NSString *)privacy { return copy[self.version<13 ? @"Privacy12" : self.version>=27 ? @"Privacy27" : @"More"]; }
- (NSString *)nameFor:(LarkStep)s {
    if (s==Access && self.version>=27) return copy[@"Access27"];
    return copy[(@[@"Title",@"Access",@"Screen",@"Folders",@"Apps"])[s]];
}
- (NSString *)listNameFor:(LarkStep)target {
    return target==Screen && self.version>=14 ? copy[@"ScreenAudio"] : [self nameFor:target];
}
- (NSString *)errorHint {
    return [NSString stringWithFormat:@"%@  %@ › %@",copy[@"Failed"],self.privacy,[self listNameFor:step]];
}

- (void)beginPage:(LarkStep)next width:(CGFloat)width height:(CGFloat)height {
    NSRect safe = (panel.screen ?: NSScreen.mainScreen).visibleFrame;
    NSRect frame = NSMakeRect(NSMidX(panel.frame)-width/2, NSMidY(panel.frame)-height/2, width, height);
    if (next==step) {
        frame.origin = NSMakePoint(NSMinX(panel.frame),NSMaxY(panel.frame)-height);
    } else if (isGuide(next)) {
        frame.origin = NSMakePoint(NSMinX(safe)+12,NSMidY(safe)-height/2);
        userMoved = NO;
    } else if (isGuide(step)) {
        frame.origin = NSMakePoint(NSMidX(safe)-width/2,NSMidY(safe)-height/2);
    }
    NSPanel *old = panel;
    panel = isGuide(next) ? guidePanel : mainPanel;
    BOOL switchWindow = old!=panel && old.visible;
    if (panel!=old) {
        if (old==guidePanel) [self stopPlacement];
        [old orderOut:nil];
        old.contentView = nil;
    }
    step = next;
    // Let a system window slide over the guide instead of obscuring controls.
    panel.level = NSNormalWindowLevel;
    [panel setFrame:fitFrame(frame,safe) display:NO];
    pageHint = nil;
    submit = nil;
    page = [[[LarkPage alloc] initWithFrame:NSMakeRect(0,0,width,height)] autorelease];
    if (isGuide(next)) page.guideTarget = self;
    panel.contentView = page;
    if (switchWindow) [panel makeKeyAndOrderFront:nil];
}

- (LarkButton *)button:(NSString *)key style:(LarkStyle)style x:(CGFloat)x y:(CGFloat)y action:(SEL)action {
    LarkButton *b = [[[LarkButton alloc] init] autorelease];
    NSString *title = [key isEqual:@"More"] ? self.privacy : copy[key];
    b.accessibilityLabel = title;
    if ([key isEqual:@"Back"]) title = [@"‹  " stringByAppendingString:title];
    if ([key isEqual:@"Open"] || [key isEqual:@"More"]) title = [title stringByAppendingString:@"  ↗"];
    b.title = title;
    b.style = style;
    b.bordered = NO;
    b.target = self;
    b.action = action;
    b.focusRingType = NSFocusRingTypeExterior;
    if ([key isEqual:@"Back"] || [key isEqual:@"Later"] || [key isEqual:@"Stop"] || ([key isEqual:@"Done"] && step==Overview)) {
        b.keyEquivalent = @"\033";
        b.keyEquivalentModifierMask = 0;
    } else if ([key isEqual:@"Check"] || [key isEqual:@"Done"]) {
        b.keyEquivalent = @"\r";
        b.keyEquivalentModifierMask = 0;
    } else {
        NSString *shortcut = (@{@"Open":@",", @"More":@",",
            @"Allow":@"\r"})[key];
        if (shortcut) {
            b.keyEquivalent = shortcut;
            b.keyEquivalentModifierMask = NSEventModifierFlagCommand;
            b.toolTip = [@"⌘" stringByAppendingString:shortcut.uppercaseString];
        }
    }
    b.font = [NSFont systemFontOfSize:style==Link ? 12 : 13 weight:style == Plain ? NSFontWeightRegular : NSFontWeightMedium];
    CGFloat width = textWidth(b.title,b.font) + (style == Primary ? 30 : style == Outline ? 22 : 8);
    b.frame = NSMakeRect(x<0 ? NSWidth(page.bounds)+x-width : x, y, width, style == Outline ? 30 : 34);
    [page addSubview:b];
    return b;
}

- (void)divider:(CGFloat)y inset:(CGFloat)inset {
    NSBox *line = [[[NSBox alloc] initWithFrame:NSMakeRect(inset,y,NSWidth(page.bounds)-inset-28,1)] autorelease];
    line.boxType = NSBoxSeparator;
    [page addSubview:line];
}

- (NSString *)summaryFor:(LarkStep)target {
    if (isGuide(target)) return copy[(observed & target) ? @"Granted" : @"Unconfirmed"];
    NSRange range = choiceRange(target);
    NSUInteger verified = 0, attempted = 0;
    for (NSUInteger i=range.location; i<NSMaxRange(range); i++) {
        verified += results[i]==Available;
        attempted += results[i]!=Unchecked;
    }
    if (verified) return [NSString stringWithFormat:@"%lu/%lu %@",(unsigned long)verified,
        (unsigned long)range.length,copy[target==Apps ? @"Granted" : @"Available"]];
    if (attempted) return copy[@"Unconfirmed"];
    if ([chosen intersectsIndexesInRange:range])
        return [NSString stringWithFormat:@"%@ · %@",copy[@"Selected"],copy[@"Unchecked"]];
    return copy[@"Unchecked"];
}

- (void)overviewRow:(LarkStep)target y:(CGFloat)y {
    NSString *name = [self nameFor:target];
    NSString *hint = copy[(@[@"",@"AccessHint",@"ScreenHint",@"FoldersHint",@"AppsHint"])[target]];
    NSString *state = [self summaryFor:target];
    LarkButton *row = [[[LarkButton alloc] initWithFrame:NSMakeRect(19,y,NSWidth(page.bounds)-38,61)] autorelease];
    row.style = Row;
    row.title = name;
    row.target = self;
    row.action = @selector(selectStep:);
    row.tag = target;
    row.bordered = NO;
    row.keyEquivalent = [@(target) stringValue];
    row.keyEquivalentModifierMask = NSEventModifierFlagCommand;
    row.focusRingType = NSFocusRingTypeExterior;
    row.accessibilityLabel = [NSString stringWithFormat:@"%@, %@, %@",name,hint,state];
    row.toolTip = [@"⌘" stringByAppendingString:row.keyEquivalent];
    [page addSubview:row];

    NSString *symbolName = (@[@"",@"cursorarrow.click.2",@"display",@"folder",@"macwindow.on.rectangle"])[target];
    LarkPlate *tile = [[[LarkPlate alloc] initWithFrame:NSMakeRect(9,14,34,34)] autorelease];
    tile.accent = YES;
    [row addSubview:tile];
    icon(tile,symbol(symbolName,17) ?: symbol(@"gearshape",17),NSMakeRect(6,6,22,22)).contentTintColor = NSColor.controlAccentColor;
    CGFloat right = NSWidth(row.bounds)-30;
    BOOL granted = isGuide(target) && (observed & target);
    CGFloat w = textWidth(state,[NSFont systemFontOfSize:12])+6;
    CGFloat available = right-w-65;
    label(row,name,NSMakeRect(55,10,available,21),14,NSFontWeightSemibold,NSColor.labelColor);
    label(row,hint,NSMakeRect(55,31,available,30),12,NSFontWeightRegular,ink(0.69));
    label(row,state,NSMakeRect(right-w,22,w,19),12,NSFontWeightRegular,
        granted ? success() : ink(0.68)).alignment = NSTextAlignmentRight;
    icon(row,symbol(@"chevron.right",12),NSMakeRect(right+8,23,14,15)).contentTintColor = ink(0.55);
}

- (void)overview:(id)sender {
    if (batch) return;
    observed = [self status];
    notice = nil;
    failed = NO;
    [self beginPage:Overview width:496 height:450];
    NSString *name = executable.lastPathComponent;
    BOOL legacy = [name isEqual:@"cc-connect-next"];
    icon(page,NSApp.applicationIconImage,NSMakeRect(22,31,48,48));
    label(page,@"Codex on Lark",NSMakeRect(74,33,218,18),12,NSFontWeightMedium,ink(0.70));
    label(page,copy[@"Title"],NSMakeRect(73,49,222,30),21,NSFontWeightSemibold,NSColor.labelColor);
    [self button:@"More" style:Plain x:-24 y:37 action:@selector(openSettings:)];
    pageHint = label(page,copy[legacy ? @"LegacyIntro" : @"Intro"],NSMakeRect(27,87,442,36),13,NSFontWeightRegular,ink(0.75));
    for (LarkStep i=Access; i<=Apps; i++) {
        CGFloat y = 121+(i-1)*62;
        if (i!=Access) [self divider:y-1 inset:74];
        [self overviewRow:i y:y];
    }
    [self divider:375 inset:28];
    // Never present an arbitrary filename as a command to paste into a shell.
    if (legacy || [name isEqual:@"codex-on-lark"]) {
        label(page,copy[@"Reopen"],NSMakeRect(27,389,300,18),12,NSFontWeightRegular,ink(0.69));
        NSTextField *command = label(page,[name stringByAppendingString:@" permissions setup"],
            NSMakeRect(27,410,255,21),12,NSFontWeightRegular,ink(0.9));
        command.font = [NSFont monospacedSystemFontOfSize:12 weight:NSFontWeightRegular];
        command.selectable = YES;
        NSButton *copyButton = [NSButton buttonWithImage:symbol(@"doc.on.doc",13) target:self action:@selector(copyCommand:)];
        copyButton.title = copy[@"CopyCommand"];
        copyButton.imagePosition = NSImageOnly;
        copyButton.bordered = NO;
        copyButton.accessibilityLabel = copyButton.toolTip = copyButton.title;
        copyButton.keyEquivalent = @"c";
        copyButton.keyEquivalentModifierMask = NSEventModifierFlagCommand;
        copyButton.frame = NSMakeRect(32+textWidth(command.stringValue,command.font),406,26,24);
        [page addSubview:copyButton];
    }
    BOOL done = observed != 0;
    for (NSUInteger i=0; i<7; i++) done |= results[i]==Available;
    [self button:done ? @"Done" : @"Later" style:Primary x:-28 y:395 action:@selector(finish:)];
}

- (void)selectStep:(NSButton *)sender {
    if (batch || step!=Overview) return;
    failed = NO;
    notice = nil;
    LarkStep next = sender.tag;
    if (isGuide(next)) {
        [self guide:next];
        if (!(observed & next)) {
            [self startPlacement];
            [self openSettings:nil];
        }
    } else {
        [self choices:next];
    }
}

- (BOOL)openPane:(LarkStep)target {
    NSString *url = [@"x-apple.systempreferences:com.apple.preference.security?" stringByAppendingString:pane(target)];
    return [NSWorkspace.sharedWorkspace openURL:[NSURL URLWithString:url]];
}

- (pid_t)settingsPID {
    return [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.systempreferences"].firstObject.processIdentifier;
}
- (NSRect)settingsFrame { return settingsBounds(self.settingsPID); }

// Observe only geometry notifications and only with existing Accessibility
// access. No UI tree, list membership, additional prompt or polling.
- (void)observeGeometry:(pid_t)pid {
    if (geometryObserver && observedSettingsPID==pid) return;
    if (geometryObserver) {
        CFRunLoopRemoveSource(CFRunLoopGetMain(),AXObserverGetRunLoopSource(geometryObserver),kCFRunLoopCommonModes);
        CFRelease(geometryObserver);
        geometryObserver = NULL;
    }
    if (pid<=0 || !(observed & Access) || !AXIsProcessTrusted()) return;
    AXObserverRef observer = NULL;
    if (AXObserverCreate(pid,settingsMoved,&observer)!=kAXErrorSuccess) return;
    AXUIElementRef app = AXUIElementCreateApplication(pid);
    if (!app) { CFRelease(observer); return; }
    AXUIElementSetMessagingTimeout(app,0.1);
    AXError move = AXObserverAddNotification(observer,app,kAXWindowMovedNotification,self);
    AXError resize = AXObserverAddNotification(observer,app,kAXWindowResizedNotification,self);
    CFRelease(app);
    if (move!=kAXErrorSuccess && resize!=kAXErrorSuccess) { CFRelease(observer); return; }
    geometryObserver = observer;
    observedSettingsPID = pid;
    CFRunLoopAddSource(CFRunLoopGetMain(),AXObserverGetRunLoopSource(observer),kCFRunLoopCommonModes);
}
- (void)windowWillMove:(NSNotification *)note { userMoved = YES; }
- (void)startPlacement {
    NSNotificationCenter *workspace = NSWorkspace.sharedWorkspace.notificationCenter;
    [workspace addObserver:self selector:@selector(settingsChanged:) name:NSWorkspaceDidActivateApplicationNotification object:nil];
    [workspace addObserver:self selector:@selector(settingsChanged:) name:NSWorkspaceActiveSpaceDidChangeNotification object:nil];
    [NSNotificationCenter.defaultCenter addObserver:self selector:@selector(settingsChanged:)
        name:NSApplicationDidChangeScreenParametersNotification object:nil];
}
- (void)stopPlacement {
    [self observeGeometry:0];
    [NSObject cancelPreviousPerformRequestsWithTarget:self selector:@selector(placeGuide) object:nil];
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:self];
    [NSNotificationCenter.defaultCenter removeObserver:self name:NSApplicationDidChangeScreenParametersNotification object:nil];
}
- (void)settingsChanged:(NSNotification *)note {
    if (![NSWorkspace.sharedWorkspace.frontmostApplication.bundleIdentifier isEqual:@"com.apple.systempreferences"]) return;
    [self schedulePlacement];
}
- (void)schedulePlacement {
    [NSObject cancelPreviousPerformRequestsWithTarget:self selector:@selector(placeGuide) object:nil];
    [self performSelector:@selector(placeGuide) withObject:nil afterDelay:0.4];
}
- (void)placeGuide {
    if (!isGuide(step) || userMoved || dragging || !panel.visible || (observed & step)) return;
    [self observeGeometry:self.settingsPID];
    NSRect settings = self.settingsFrame;
    if (NSIsEmptyRect(settings)) return;
    NSRect safe = settingsScreen(settings,panel.screen ?: NSScreen.mainScreen).visibleFrame;
    NSRect next = besideSettings(panel.frame,safe,settings);
    [panel setFrame:next display:YES];
    if (!NSIntersectsRect(settings,next) &&
        [NSWorkspace.sharedWorkspace.frontmostApplication.bundleIdentifier isEqual:@"com.apple.systempreferences"])
        [panel orderFrontRegardless];
}

- (void)openSettings:(id)sender {
    if (batch) return;
    failed = ![self openPane:step];
    if (!failed && isGuide(step)) notice = nil;
    if (isGuide(step)) {
        if (failed || sender) [self guide:step];
        if (!failed) { userMoved = NO; [self schedulePlacement]; }
    } else if (step==Overview) {
        pageHint.stringValue = failed ? [NSString stringWithFormat:@"%@  %@",copy[@"Failed"],self.privacy]
            : copy[[executable.lastPathComponent isEqual:@"cc-connect-next"] ? @"LegacyIntro" : @"Intro"];
    } else {
        [self choices:step];
    }
}

// Name the destination in the guide. A window frame alone cannot tell us
// where the corresponding system control is.
- (LarkDragStrip *)dragSourceFor:(LarkStep)target width:(CGFloat)width checking:(BOOL)checking {
    NSString *list = [self listNameFor:target];
    NSFont *font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
    CGFloat textArea = MIN(width-46,textWidth(list,font)+16);
    CGFloat listY = checking ? 143 : 173;
    CGFloat listHeight = MAX(18,messageHeight(list,textArea,font,NSTextAlignmentCenter));
    CGFloat height = listY+listHeight+2;
    CGFloat mid = width/2;
    LarkDragStrip *strip = [[[LarkDragStrip alloc] initWithFrame:NSMakeRect(8,8,width,height)] autorelease];
    strip.file = executable;
    strip.target = self;
    strip.accessibilityElement = YES;
    strip.accessibilityRole = NSAccessibilityButtonRole;
    strip.accessibilityLabel = [NSString stringWithFormat:@"%@, %@ %@",executable.lastPathComponent,copy[@"Drag"],list];
    strip.accessibilityHelp = copy[@"Alternative"];
    strip.toolTip = strip.accessibilityHelp;
    filename(strip,executable.lastPathComponent,NSMakeRect(24,9,width-48,21));
    NSImageView *bird = icon(strip,NSApp.applicationIconImage,NSMakeRect(mid-48,36,96,96));
    NSImageView *hand = nil;
    if (!checking) {
        hand = icon(strip,NSCursor.openHandCursor.image,NSMakeRect(mid+12,99,27,27));
        label(strip,copy[@"Drag"],NSMakeRect(4,141,width-8,21),13,NSFontWeightMedium,NSColor.labelColor).alignment = NSTextAlignmentCenter;
    }
    CGFloat x = floor(mid-(textArea+19)/2);
    icon(strip,symbol(@"list.bullet.rectangle",16),NSMakeRect(x,listY+floor((listHeight-18)/2),20,18)).contentTintColor = NSColor.linkColor;
    label(strip,list,NSMakeRect(x+19,listY,textArea,listHeight),
        13,NSFontWeightSemibold,NSColor.linkColor).alignment = NSTextAlignmentCenter;
    if (panel.visible && !notice && !failed) {
        // Let the guide settle beside Settings before demonstrating the grip.
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, 500*NSEC_PER_MSEC),dispatch_get_main_queue(),^{
            if (!strip.window.visible || strip.trackingPress || strip.hovering ||
                NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) return;
            [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
                context.duration = 0.35;
                hand.image = NSCursor.closedHandCursor.image;
                [[bird animator] setFrameOrigin:NSMakePoint(mid-48,45)];
                [[hand animator] setFrameOrigin:NSMakePoint(mid+12,108)];
            } completionHandler:^{
                if (!strip.window) return;
                hand.image = NSCursor.openHandCursor.image;
                [NSAnimationContext runAnimationGroup:^(NSAnimationContext *context) {
                    context.duration = 0.26;
                    [[bird animator] setFrameOrigin:NSMakePoint(mid-48,36)];
                    [[hand animator] setFrameOrigin:NSMakePoint(mid+12,99)];
                } completionHandler:nil];
            }];
        });
    }
    return strip;
}

- (void)confirmedGuide:(LarkStep)target {
    CGFloat h = messageHeight(copy[@"AllowedDetail"],292,[NSFont systemFontOfSize:12],NSTextAlignmentLeft);
    [self beginPage:target width:324 height:100+h];
    icon(page,symbol(@"checkmark.circle.fill",19),NSMakeRect(15,18,23,23)).contentTintColor = success();
    NSString *title = [NSString stringWithFormat:@"%@ · %@",[self nameFor:target],copy[@"Granted"]];
    label(page,title,NSMakeRect(44,20,262,24),14,NSFontWeightSemibold,NSColor.labelColor);
    label(page,copy[@"AllowedDetail"],NSMakeRect(15,46,292,h),12,NSFontWeightRegular,ink(0.72));
    [self button:@"Back" style:Plain x:12 y:54+h action:@selector(overview:)];
    [self button:@"Done" style:Primary x:-15 y:54+h action:@selector(finish:)];
}

// Keep occasional file actions in the native context menu, off the main path.
- (NSMenu *)programMenu {
    NSMenu *menu = [[[NSMenu alloc] initWithTitle:executable.lastPathComponent] autorelease];
    [menu addItemWithTitle:copy[@"Open"] action:@selector(openSettings:) keyEquivalent:@","].target = self;
    [menu addItemWithTitle:copy[@"Reveal"] action:@selector(reveal:) keyEquivalent:@"f"].target = self;
    [menu addItemWithTitle:copy[@"Prompt"] action:@selector(request:) keyEquivalent:@"r"].target = self;
    return menu;
}
- (void)showProgramMenu:(id)sender {
    [page.menu popUpMenuPositioningItem:nil atLocation:NSMakePoint(16,128) inView:page];
}

- (void)guide:(LarkStep)target {
    observed = [self status];
    if (observed & target) {
        [self observeGeometry:0];
        [self confirmedGuide:target];
        return;
    }
    const CGFloat width = 232, content = width-28;
    BOOL checking = [notice isEqual:@"Confirm"] || [notice isEqual:@"Pending"];
    NSString *hint = failed ? self.errorHint : copy[notice ?: (self.version<13 ? @"Tick" : @"Switch")];
    NSFont *font = [NSFont systemFontOfSize:12];
    CGFloat h = messageHeight(hint,content,font,NSTextAlignmentCenter);
    if ([notice isEqual:@"Confirm"]) h = MAX(h,messageHeight(copy[@"Pending"],content,font,NSTextAlignmentCenter));
    LarkDragStrip *strip = [self dragSourceFor:target width:width-16 checking:checking];
    CGFloat y = NSMaxY(strip.frame)+10;
    [self beginPage:target width:width height:y+h+(failed || checking ? 48 : 20)];
    page.menu = self.programMenu;
    strip.menu = page.menu;
    [page addSubview:strip];
    NSButton *back = [NSButton buttonWithImage:symbol(@"chevron.left",12) target:self action:@selector(overview:)];
    back.bordered = NO;
    back.title = copy[@"Back"];
    back.imagePosition = NSImageOnly;
    back.accessibilityLabel = back.toolTip = back.title;
    back.frame = NSMakeRect(4,12,28,28);
    [page addSubview:back];
    pageHint = label(page,hint,NSMakeRect(14,y,content,h),12,NSFontWeightRegular,ink(0.72));
    pageHint.alignment = NSTextAlignmentCenter;
    if (failed || checking) {
        LarkButton *retry = [self button:failed ? @"Open" : @"Check" style:Link x:0 y:y+h+4
            action:failed ? @selector(openSettings:) : @selector(check:)];
        [retry setFrameOrigin:NSMakePoint(round((width-NSWidth(retry.frame))/2),y+h+4)];
    }
}

- (void)unavailable:(id)sender {
    failed = NO;
    notice = @"MissingFile";
    [self guide:step];
}
- (void)reveal:(id)sender {
    [NSWorkspace.sharedWorkspace activateFileViewerSelectingURLs:@[executable]];
}
- (NSPasteboard *)clipboard { return NSPasteboard.generalPasteboard; }
- (BOOL)copyText:(NSString *)text {
    NSPasteboard *board = self.clipboard;
    [board clearContents];
    return [board setString:text forType:NSPasteboardTypeString];
}
- (void)copyCommand:(NSButton *)sender {
    NSString *name = executable.lastPathComponent;
    if (![name isEqual:@"codex-on-lark"] && ![name isEqual:@"cc-connect-next"]) return;
    if ([self copyText:[name stringByAppendingString:@" permissions setup"]]) {
        sender.image = symbol(@"checkmark",13);
        sender.accessibilityLabel = sender.toolTip = copy[@"Copied"];
    }
}
- (void)promptFor:(LarkStep)target {
    if (target==Access) AXIsProcessTrustedWithOptions((CFDictionaryRef)@{(NSString *)kAXTrustedCheckOptionPrompt:@YES});
    if (target==Screen) CGRequestScreenCaptureAccess();
}
- (void)request:(id)sender {
    if (!isGuide(step)) return;
    // AX prompts are asynchronous. Only the separate preflight can confirm.
    failed = NO;
    [self promptFor:step];
    notice = @"Confirm";
    [self guide:step];
}
- (void)check:(id)sender {
    if (!isGuide(step)) return;
    notice = @"Pending";
    [self guide:step];
}
- (void)beginDrag:(LarkDragStrip *)source {
    dragging = YES;
    NSRect settings = self.settingsFrame;
    if (NSIsEmptyRect(settings) || NSIntersectsRect(settings,panel.frame)) {
        panel.ignoresMouseEvents = YES;
        panel.alphaValue = 0;
    }
}
- (void)didDrop:(NSNumber *)operation {
    dragging = NO;
    if (!isGuide(step)) return;
    failed = NO;
    if (operation.integerValue==NSDragOperationNone) {
        notice = @"Cancelled";
    } else {
        notice = @"Confirm";
    }
    [self guide:step];
}

- (void)windowDidResignKey:(NSNotification *)note {
    // A user may have changed Settings independently. Don't replay any
    // protected operation on activation, or discard a request in flight.
    if (!batch && !isGuide(step) && note.object==panel) recheckChoices = YES;
}

- (void)windowDidBecomeKey:(NSNotification *)note {
    if (note.object!=panel || !page || dragging || batch) return;
    BOOL changed = NO;
    if (recheckChoices) {
        recheckChoices = NO;
        for (NSUInteger i=0; i<7; i++) {
            if (results[i]!=Unchecked && results[i]!=Unconfirmed) {
                results[i] = Unconfirmed;
                changed = YES;
            }
        }
    }
    if (step==Overview) {
        if (changed || observed != [self status]) [self overview:nil];
    } else if (isGuide(step)) {
        if ((observed ^ [self status]) & step) {
            notice = nil;
            [self guide:step];
        } else if (!(observed & step) && [notice isEqual:@"Confirm"] && !failed) {
            notice = @"Pending";
            pageHint.stringValue = copy[notice];
        }
    } else if (changed) {
        [self choices:step];
    }
}

// Checkboxes express intent only. Results never check a box, and returning to
// the list cannot cause a directory open or an Apple Events request.
- (NSIndexSet *)selection {
    NSMutableIndexSet *selected = [NSMutableIndexSet indexSet];
    NSRange range = choiceRange(step);
    for (NSUInteger i=range.location; i<NSMaxRange(range); i++)
        if ([chosen containsIndex:i]) [selected addIndex:i];
    return selected;
}

- (NSString *)resultKey:(NSUInteger)i {
    if (batch && batch.firstIndex==i) return @"Checking";
    switch (results[i]) {
        case Available: return i<3 ? @"Available" : @"Granted";
        case NotRunning: return @"NotRunning";
        case Blocked: return @"Denied";
        case Unconfirmed: return @"Unconfirmed";
        case Unchecked: return @"Unchecked";
    }
}

- (void)choices:(LarkStep)target {
    BOOL apps = target==Apps;
    NSRange range = choiceRange(target);
    [self beginPage:target width:468 height:144+range.length*50+69];
    LarkButton *back = [self button:@"Back" style:Plain x:23 y:27 action:@selector(overview:)];
    back.enabled = !batch;
    LarkButton *settings = [self button:@"Open" style:Plain x:-23 y:27 action:@selector(openSettings:)];
    settings.enabled = !batch;
    label(page,[self nameFor:target],NSMakeRect(27,66,414,30),21,NSFontWeightSemibold,NSColor.labelColor);
    NSArray *titles = apps ? @[@"Finder",@"System Events",@"Safari",@"Chrome"] : @[copy[@"Desktop"],copy[@"Documents"],copy[@"Downloads"]];
    BOOL retry = NO;
    for (NSUInteger i=range.location; i<NSMaxRange(range); i++) {
        NSUInteger offset = i-range.location;
        CGFloat y = 144+offset*50;
        if (offset) [self divider:y inset:28];
        NSButton *box = [NSButton checkboxWithTitle:titles[offset] target:self action:@selector(toggle:)];
        box.tag = i;
        box.frame = NSMakeRect(28,y+11,204,28);
        box.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
        box.state = [chosen containsIndex:i] ? NSControlStateValueOn : NSControlStateValueOff;
        box.enabled = !batch;
        box.keyEquivalent = [@(offset+1) stringValue];
        box.keyEquivalentModifierMask = NSEventModifierFlagCommand;
        [page addSubview:box];
        NSString *value = copy[[self resultKey:i]];
        BOOL verified = results[i]==Available && (!batch || batch.firstIndex!=i);
        retry |= results[i]!=Unchecked && results[i]!=Available;
        box.accessibilityHelp = value;
        if (batch && batch.firstIndex==i) {
            value = [NSString stringWithFormat:@"%@  %lu/%lu",value,(unsigned long)(batchSize-batch.count+1),(unsigned long)batchSize];
        } else if (results[i]==Unchecked) {
            continue;
        }
        label(page,value,NSMakeRect(234,y+16,206,23),13,NSFontWeightRegular,
            verified ? success() : ink(0.67)).alignment = NSTextAlignmentRight;
    }
    NSString *hint = retry ? (apps ? @"RetryHint" : @"RetryFolders") : (apps ? @"AppHelp" : @"FolderHelp");
    pageHint = label(page,failed ? self.errorHint : copy[hint],NSMakeRect(27,101,414,42),13,NSFontWeightRegular,ink(0.74));
    CGFloat y = NSHeight(page.bounds)-54;
    [self divider:y-15 inset:28];
    if (!failed && retry && !self.selection.count) pageHint.stringValue = copy[@"Recheck"];
    if (batch) {
        pageHint.stringValue = copy[apps ? @"AppHelp" : @"FolderHelp"];
        if (batch.count>1) [self button:@"Stop" style:Outline x:-28 y:y action:@selector(stopAfterItem:)];
    } else {
        submit = [self button:@"Allow" style:Primary x:-28 y:y action:@selector(submit:)];
        [self toggle:nil];
    }
}

- (void)toggle:(NSButton *)sender {
    if (batch) return;
    if (sender) {
        if (sender.state==NSControlStateValueOn) [chosen addIndex:sender.tag];
        else [chosen removeIndex:sender.tag];
    }
    NSIndexSet *selected = self.selection;
    NSRange range = choiceRange(step);
    BOOL done = NO, retry = NO;
    for (NSUInteger i=range.location; i<NSMaxRange(range); i++) {
        done |= results[i]==Available;
        if ([selected containsIndex:i]) retry |= results[i]!=Unchecked;
    }
    done = done && !selected.count;
    NSString *title = copy[done ? @"Done" : retry ? @"Retry" : @"Allow"];
    if (selected.count) title = [NSString stringWithFormat:@"%@ (%lu)",title,(unsigned long)selected.count];
    submit.title = title;
    submit.accessibilityLabel = title;
    CGFloat width = textWidth(title,submit.font)+32;
    submit.frame = NSMakeRect(NSWidth(page.bounds)-28-width, NSMinY(submit.frame), width, 34);
    submit.action = done ? @selector(finish:) : @selector(submit:);
    submit.enabled = selected.count || done;
}

// Only the two OS boundaries below may prompt for choices. Never enumerate
// a directory, send an event, or launch a target to check its availability.
- (int)openDirectory:(NSSearchPathDirectory)dir {
    NSURL *url = [[NSFileManager defaultManager] URLsForDirectory:dir inDomains:NSUserDomainMask].firstObject;
    if (!url) return ENOENT;
    int fd = open(url.fileSystemRepresentation, O_RDONLY | O_DIRECTORY);
    if (fd == -1) return errno;
    close(fd);
    return 0;
}

- (OSStatus)requestAutomation:(NSString *)bundle {
    if (![NSRunningApplication runningApplicationsWithBundleIdentifier:bundle].count) return procNotFound;
    NSAppleEventDescriptor *target = [NSAppleEventDescriptor descriptorWithBundleIdentifier:bundle];
    if (!target.aeDesc) return paramErr;
    return AEDeterminePermissionToAutomateTarget(target.aeDesc, typeWildCard, typeWildCard, true);
}

- (ChoiceResult)requestItem:(NSUInteger)i {
    if (i<3) {
        NSSearchPathDirectory dirs[] = {NSDesktopDirectory,NSDocumentDirectory,NSDownloadsDirectory};
        int error = [self openDirectory:dirs[i]];
        if (!error) return Available;
        return error==EACCES || error==EPERM ? Blocked : Unconfirmed;
    }
    NSArray *apps = @[@"com.apple.finder",@"com.apple.systemevents",@"com.apple.Safari",@"com.google.Chrome"];
    switch ([self requestAutomation:apps[i-3]]) {
        case noErr: return Available;
        case errAEEventNotPermitted: return Blocked;
        case procNotFound: return NotRunning;
        default: return Unconfirmed;
    }
}

- (void)requestNext {
    NSUInteger index = batch.firstIndex;
    [self choices:step];
    // Both open(2) and AEDeterminePermissionToAutomateTarget can block on
    // authentication. The main queue alone owns the batch and advances it.
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED,0), ^{
        @autoreleasepool {
            ChoiceResult result = [self requestItem:index];
            dispatch_async(dispatch_get_main_queue(), ^{
                if (!self->batch) return; // window closed while prompting
                self->results[index] = result;
                if (result==Available) [self->chosen removeIndex:index];
                [self->batch removeIndex:index];
                if (self->batch.count) {
                    [self requestNext];
                } else {
                    [self->batch release];
                    self->batch = nil;
                    [self choices:self->step];
                }
            });
        }
    });
}

- (void)submit:(id)sender {
    if (batch || (step!=Folders && step!=Apps)) return;
    NSIndexSet *selected = self.selection;
    if (!selected.count) return;
    failed = recheckChoices = NO;
    batch = [selected mutableCopy];
    batchSize = selected.count;
    [self requestNext];
}

- (void)stopAfterItem:(NSButton *)sender {
    if (!batch) return;
    NSUInteger current = batch.firstIndex;
    [batch removeAllIndexes];
    [batch addIndex:current];
    sender.enabled = NO;
}

- (void)finish:(id)sender { [panel close]; }
- (void)windowWillClose:(NSNotification *)note {
    [self stopPlacement];
    [NSObject cancelPreviousPerformRequestsWithTarget:self];
    [batch release];
    batch = nil;
    [NSApp stop:nil];
}
- (void)run {
    [self overview:nil];
    [panel makeKeyAndOrderFront:nil];
    [NSApp activateIgnoringOtherApps:YES];
    [NSApp run];
}
@end

int panel(const char *path, const char *labels, const void *iconBytes, size_t length) {
    @autoreleasepool {
        if (![NSThread isMainThread]) return 0;
        CFDictionaryRef session = CGSessionCopyCurrentDictionary();
        if (!session) return 0;
        BOOL active = CFDictionaryGetValue(session, kCGSessionOnConsoleKey) == kCFBooleanTrue;
        CFRelease(session);
        if (!active) return 0;
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        NSData *png = [NSData dataWithBytes:iconBytes length:length];
        NSApp.applicationIconImage = [[[NSImage alloc] initWithData:png] autorelease];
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
