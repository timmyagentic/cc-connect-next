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

@interface LarkPage : NSView
@end
@implementation LarkPage
- (BOOL)isFlipped { return YES; }
- (void)drawRect:(NSRect)rect {
    [surface() setFill];
    NSRectFill(rect);
}
@end

static CGFloat textWidth(NSString *text, NSFont *font) {
    return ceil([text sizeWithAttributes:@{NSFontAttributeName:font}].width);
}

static void filename(NSView *view, NSString *name, NSRect frame) {
    NSTextField *field = label(view,name,frame,14,NSFontWeightSemibold,NSColor.labelColor);
    field.maximumNumberOfLines = 1;
    field.lineBreakMode = NSLineBreakByTruncatingMiddle;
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

// This is a drawing, never an interactive switch or a local drop destination.
// Its arrow and target share one coordinate system even if either window moves.
@interface LarkExample : NSView
@property BOOL checkbox;
@end
@implementation LarkExample
- (void)drawRect:(NSRect)rect {
    [NSColor.controlAccentColor setFill];
    if (self.checkbox) {
        [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(12,3,18,18) xRadius:4 yRadius:4] fill];
        [NSColor.whiteColor setStroke];
        NSBezierPath *mark = [NSBezierPath bezierPath];
        mark.lineWidth = 2;
        [mark moveToPoint:NSMakePoint(16,12)];
        [mark lineToPoint:NSMakePoint(20,8)];
        [mark lineToPoint:NSMakePoint(26,16)];
        [mark stroke];
    } else {
        [[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(1,2,36,20) xRadius:10 yRadius:10] fill];
        [NSColor.whiteColor setFill];
        [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(19,4,16,16)] fill];
    }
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
    if (self.style == Link) color = NSColor.linkColor;
    if (!self.enabled) color = ink(0.46);
    NSDictionary *attrs = @{NSFontAttributeName:self.font, NSForegroundColorAttributeName:color};
    NSSize size = [self.title sizeWithAttributes:attrs];
    CGFloat x = self.style==Link ? 24 : round((NSWidth(self.bounds)-size.width)/2);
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
    NSBezierPath *shape = [NSBezierPath bezierPathWithRoundedRect:NSInsetRect(self.bounds, 0.5, 0.5) xRadius:14 yRadius:14];
    [surface() setFill];
    [shape fill];
    [[NSColor.controlAccentColor colorWithAlphaComponent:self.trackingPress ? 0.18 : self.hovering ? 0.13 : 0.07] setFill];
    [shape fill];
    [[NSColor.controlAccentColor colorWithAlphaComponent:self.hovering ? 0.85 : 0.5] setStroke];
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

// Window bounds are for placement only. They reveal neither list membership
// nor the position of a control. No AX inspection, screenshots or TCC reads.
static NSRect settingsBounds(void) {
    NSRunningApplication *app = [NSRunningApplication runningApplicationsWithBundleIdentifier:@"com.apple.systempreferences"].firstObject;
    if (!app || !NSScreen.screens.count) return NSZeroRect;
    CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
    NSRect bounds = NSZeroRect;
    for (NSDictionary *window in (NSArray *)windows) {
        if ([window[(NSString *)kCGWindowOwnerPID] intValue] != app.processIdentifier ||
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
    NSRect left = fitFrame(frame,safe);
    if (NSIsEmptyRect(settings) || !NSIntersectsRect(left,settings)) return left;
    NSRect right = left;
    left.origin.x = NSMinX(safe)+12;
    right.origin.x = NSMaxX(safe)-NSWidth(frame)-12;
    left = fitFrame(left,safe);
    right = fitFrame(right,safe);
    if (!NSIntersectsRect(left,settings)) return left;
    if (!NSIntersectsRect(right,settings)) return right;
    NSRect above = fitFrame(NSMakeRect(left.origin.x,NSMaxY(safe)-NSHeight(frame)-12,NSWidth(frame),NSHeight(frame)),safe);
    if (!NSIntersectsRect(above,settings)) return above;
    NSRect below = fitFrame(NSMakeRect(left.origin.x,NSMinY(safe)+12,NSWidth(frame),NSHeight(frame)),safe);
    if (!NSIntersectsRect(below,settings)) return below;
    // No room. Keep the title bar reachable, behind Settings, and hide the
    // source window for the duration of a drag if the windows still overlap.
    return NSWidth(NSIntersectionRect(left,settings)) <= NSWidth(NSIntersectionRect(right,settings)) ? left : right;
}

typedef NS_ENUM(NSInteger, GuideMode) { FindRow, AddFile, WithoutDrag };
static BOOL isGuide(LarkStep s) { return s==Access || s==Screen; }
static NSRange choiceRange(LarkStep s) { return s==Apps ? NSMakeRange(3,4) : NSMakeRange(0,3); }

@interface LarkAssistant : NSObject <NSWindowDelegate> {
    NSDictionary *copy;
    NSURL *executable;
    NSPanel *panel;
    LarkPage *page;
    NSTextField *pageHint;
    LarkStep step;
    NSInteger observed;
    GuideMode mode;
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
@end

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
    }
    return self;
}

- (void)dealloc {
    panel.delegate = nil;
    [panel release];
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
- (NSString *)listName {
    return step==Screen && self.version>=14 ? copy[@"ScreenAudio"] : [self nameFor:step];
}
- (NSString *)errorHint {
    return [NSString stringWithFormat:@"%@  %@ › %@",copy[@"Failed"],self.privacy,self.listName];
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
    step = next;
    // A floating guide could obscure authentication, the drop or a switch.
    panel.level = NSNormalWindowLevel;
    [panel setFrame:fitFrame(frame,safe) display:NO];
    pageHint = nil;
    submit = nil;
    page = [[[LarkPage alloc] initWithFrame:NSMakeRect(0,0,width,height)] autorelease];
    panel.contentView = page;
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
        NSString *shortcut = (@{@"Open":@",", @"More":@",", @"Alternative":@"/", @"Prompt":@"r", @"Reveal":@"f",
            @"Missing":@"d", @"Listed":@"d", @"CopyPath":@"c", @"Allow":@"\r"})[key];
        if (shortcut) {
            b.keyEquivalent = shortcut;
            b.keyEquivalentModifierMask = NSEventModifierFlagCommand;
            b.toolTip = [@"⌘" stringByAppendingString:shortcut.uppercaseString];
        }
    }
    b.font = [NSFont systemFontOfSize:13 weight:style == Plain ? NSFontWeightRegular : NSFontWeightMedium];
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
    mode = FindRow;
    notice = nil;
    LarkStep next = sender.tag;
    if (isGuide(next)) {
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

- (NSRect)settingsFrame { return settingsBounds(); }
- (void)windowWillMove:(NSNotification *)note { userMoved = YES; }
- (void)placeGuide {
    if (!isGuide(step) || userMoved || dragging || !panel.visible || panel.keyWindow) return;
    NSRect safe = (panel.screen ?: NSScreen.mainScreen).visibleFrame;
    [panel setFrame:besideSettings(panel.frame,safe,self.settingsFrame) display:YES];
}

- (void)openSettings:(id)sender {
    if (batch) return;
    failed = ![self openPane:step];
    if (isGuide(step)) {
        if (failed || sender) [self guide:step];
        // A single placement after the handoff. Never chase a moving window.
        [NSObject cancelPreviousPerformRequestsWithTarget:self selector:@selector(placeGuide) object:nil];
        if (!failed) [self performSelector:@selector(placeGuide) withObject:nil afterDelay:0.45];
    } else if (step==Overview) {
        pageHint.stringValue = failed ? [NSString stringWithFormat:@"%@  %@",copy[@"Failed"],self.privacy]
            : copy[[executable.lastPathComponent isEqual:@"cc-connect-next"] ? @"LegacyIntro" : @"Intro"];
    } else {
        [self choices:step];
    }
}

// The user's observation determines which instructions to show. The public
// preflight calls say nothing about whether a disabled row already exists.
- (void)exampleAt:(CGFloat)y {
    BOOL split = step==Screen && self.version>=14;
    CGFloat width = NSWidth(page.bounds)-48;
    LarkPlate *example = [[[LarkPlate alloc] initWithFrame:NSMakeRect(24,y,width,split ? 123 : 91)] autorelease];
    [page addSubview:example];
    icon(example,symbol(@"gearshape.fill",14),NSMakeRect(13,11,17,17)).contentTintColor = ink(0.68);
    label(example,self.listName,NSMakeRect(36,11,width-102,20),13,NSFontWeightSemibold,NSColor.labelColor);
    label(example,copy[@"Example"],NSMakeRect(width-65,12,53,18),11,NSFontWeightMedium,ink(0.64)).alignment = NSTextAlignmentRight;

    LarkPlate *row = [[[LarkPlate alloc] initWithFrame:NSMakeRect(9,36,width-18,45)] autorelease];
    row.accent = YES;
    [example addSubview:row];
    icon(row,NSApp.applicationIconImage,NSMakeRect(10,8,29,29));
    filename(row,executable.lastPathComponent,NSMakeRect(45,13,width-159,21));
    icon(row,symbol(@"arrow.right",17),NSMakeRect(width-106,11,24,23)).contentTintColor = NSColor.controlAccentColor;
    LarkExample *control = [[[LarkExample alloc] initWithFrame:NSMakeRect(width-68,11,38,24)] autorelease];
    control.checkbox = self.version<13;
    [row addSubview:control];
    if (split) {
        icon(example,symbol(@"nosign",13),NSMakeRect(13,92,17,17)).contentTintColor = ink(0.62);
        label(example,copy[@"AudioOnly"],NSMakeRect(36,92,width-49,22),12,NSFontWeightRegular,ink(0.64));
    }
    example.accessibilityElement = YES;
    example.accessibilityRole = NSAccessibilityImageRole;
    example.accessibilityLabel = [NSString stringWithFormat:@"%@, %@, %@, %@",copy[@"Example"],self.listName,
        executable.lastPathComponent,copy[self.version<13 ? @"Tick" : @"Switch"]];
}

- (void)dragSourceAt:(CGFloat)y {
    CGFloat width = NSWidth(page.bounds)-48;
    NSString *drag = [NSString stringWithFormat:@"%@ › %@",copy[self.version<13 ? @"Settings12" : @"Drag"],self.listName];
    LarkDragStrip *strip = [[[LarkDragStrip alloc] initWithFrame:NSMakeRect(24,y,width,76)] autorelease];
    strip.file = executable;
    strip.target = self;
    strip.accessibilityElement = YES;
    strip.accessibilityRole = NSAccessibilityButtonRole;
    strip.accessibilityLabel = [NSString stringWithFormat:@"%@, %@",executable.lastPathComponent,drag];
    strip.accessibilityHelp = copy[@"Alternative"];
    strip.toolTip = executable.path;
    icon(strip,NSApp.applicationIconImage,NSMakeRect(12,18,39,39));
    NSTextField *destination = label(strip,drag,NSMakeRect(59,36,width-94,34),12,NSFontWeightRegular,ink(0.76));
    BOOL wraps = textWidth(drag,destination.font)>width-100;
    if (!wraps) [destination setFrameOrigin:NSMakePoint(59,41)];
    filename(strip,executable.lastPathComponent,NSMakeRect(59,wraps ? 12 : 18,width-100,20));
    [page addSubview:strip];
    icon(page,symbol(@"arrow.down",15),NSMakeRect(44,y+84,20,20)).contentTintColor = NSColor.controlAccentColor;
    label(page,copy[@"Then"],NSMakeRect(72,y+86,width-48,20),12,NSFontWeightMedium,ink(0.78));
}

- (void)guide:(LarkStep)target {
    observed = [self status];
    BOOL granted = (observed & target)!=0;
    BOOL split = target==Screen && self.version>=14;
    CGFloat width = 390;
    if (split) width = MAX(width,158+textWidth(copy[@"ScreenAudio"],[NSFont systemFontOfSize:13 weight:NSFontWeightSemibold]));
    if (mode==WithoutDrag && !granted) {
        NSFont *font = [NSFont systemFontOfSize:13 weight:NSFontWeightMedium];
        width = MAX(width,134+textWidth(copy[@"Prompt"],font)+textWidth(copy[@"Reveal"],font)+textWidth(copy[@"CopyPath"],font));
    }
    BOOL extra = failed || notice || mode!=AddFile;
    CGFloat y = extra ? 144 : 106;
    CGFloat diagramHeight = split ? 123 : 91;
    CGFloat body = y + diagramHeight + (mode==AddFile ? 111 : 0);
    CGFloat height = granted ? 211 : body+(mode==WithoutDrag ? 150 : 107);
    [self beginPage:target width:width height:height];
    [self button:@"Back" style:Plain x:19 y:27 action:@selector(overview:)];
    if (!granted) [self button:@"Open" style:Plain x:-19 y:27 action:@selector(openSettings:)];
    label(page,[self nameFor:step],NSMakeRect(23,66,width-152,30),20,NSFontWeightSemibold,NSColor.labelColor);
    NSString *status = copy[granted ? @"Granted" : @"Unconfirmed"];
    label(page,status,NSMakeRect(width-136,72,112,21),13,NSFontWeightMedium,
        granted ? success() : ink(0.7)).alignment = NSTextAlignmentRight;
    if (granted) {
        icon(page,symbol(@"checkmark.circle.fill",16),NSMakeRect(width-49-textWidth(status,[NSFont systemFontOfSize:13 weight:NSFontWeightMedium]),72,18,18)).contentTintColor = success();
        label(page,copy[@"AllowedDetail"],NSMakeRect(23,102,width-46,44),13,NSFontWeightRegular,ink(0.74));
        [self button:@"Done" style:Primary x:-24 y:height-56 action:@selector(finish:)];
        return;
    }
    if (extra) {
        NSString *hint = failed ? self.errorHint : copy[notice ?: (mode==WithoutDrag ? @"Fallback" : self.version<13 ? @"Tick" : @"Switch")];
        pageHint = label(page,hint,NSMakeRect(23,101,width-46,41),13,NSFontWeightRegular,ink(0.80));
    }
    if (mode==AddFile) {
        [self dragSourceAt:y];
        y += 111;
    }
    [self exampleAt:y];
    if (mode==WithoutDrag) {
        LarkButton *prompt = [self button:@"Prompt" style:Outline x:24 y:body+13 action:@selector(request:)];
        [self button:@"Reveal" style:Outline x:NSMaxX(prompt.frame)+7 y:body+13 action:@selector(reveal:)];
        [self button:@"CopyPath" style:Outline x:-24 y:body+13 action:@selector(copyPath:)];
        body += 43;
    }
    LarkButton *disclosure = [self button:mode==AddFile ? @"Listed" : @"Missing" style:Link x:20 y:body+4 action:@selector(changeMode:)];
    [disclosure setFrameSize:NSMakeSize(width-40,34)];
    disclosure.accessibilityExpanded = mode==AddFile;
    icon(disclosure,symbol(mode==AddFile ? @"chevron.up" : @"chevron.down",11),NSMakeRect(5,10,14,14)).contentTintColor = NSColor.linkColor;
    [self divider:body+43 inset:24];
    if (mode!=WithoutDrag) [self button:@"Alternative" style:Plain x:19 y:height-53 action:@selector(alternative:)];
    [self button:@"Check" style:Primary x:-24 y:height-53 action:@selector(check:)];
}

- (void)changeMode:(id)sender {
    mode = mode==AddFile ? FindRow : AddFile;
    notice = nil;
    [self guide:step];
}
- (void)alternative:(id)sender {
    mode = WithoutDrag;
    failed = NO;
    notice = nil;
    [self guide:step];
}
- (void)unavailable:(id)sender {
    mode = WithoutDrag;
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
- (void)copyPath:(LarkButton *)sender {
    if ([self copyText:executable.path]) {
        sender.title = copy[@"Copied"];
        sender.accessibilityLabel = sender.title;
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
    mode = FindRow;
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
        mode = FindRow;
        notice = @"Confirm";
    }
    [self guide:step];
}

- (void)windowDidResignKey:(NSNotification *)note {
    // A user may have changed Settings independently. Don't replay any
    // protected operation on activation, or discard a request in flight.
    if (!batch && !isGuide(step)) recheckChoices = YES;
}

- (void)windowDidBecomeKey:(NSNotification *)note {
    if (!page || dragging || batch) return;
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
            mode = FindRow;
            notice = nil;
            [self guide:step];
        } else if (!(observed & step) && mode==FindRow && !failed) {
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
