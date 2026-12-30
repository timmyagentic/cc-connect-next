// This fixture runs offscreen, with no system settings, TCC probes or grants.
#import "../panel_darwin.m"
#include <assert.h>

static void checkLayout(NSView *parent) {
    for (NSView *a in parent.subviews) {
        if ([a isKindOfClass:NSBox.class]) continue;
        assert(NSContainsRect(parent.bounds,a.frame));
        if ([a isKindOfClass:NSButton.class]) {
            NSButton *b = (NSButton *)a;
            assert(b.title.length);
            if ([b isKindOfClass:LarkButton.class]) assert(textWidth(b.title,b.font)<=NSWidth(b.bounds));
            for (NSView *other in parent.subviews)
                if (other!=b && [other isKindOfClass:NSButton.class])
                    assert(!NSIntersectsRect(b.frame,other.frame));
        }
        if ([a isKindOfClass:NSTextField.class]) {
            NSTextField *field = (NSTextField *)a;
            assert(field.stringValue.length);
            for (NSString *name in @[NSAppearanceNameDarkAqua,NSAppearanceNameAqua]) {
                NSAppearance *appearance = [NSAppearance appearanceNamed:name];
                [appearance performAsCurrentDrawingAppearance:^{
                    NSColor *text = [field.textColor colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
                    assert(isDark(appearance) ? text.greenComponent>0.6 : text.greenComponent<0.55);
                }];
            }
            NSSize size = [field.cell cellSizeForBounds:NSMakeRect(0,0,NSWidth(field.bounds),1000)];
            if (ceil(size.height)>NSHeight(field.bounds)+1)
                NSLog(@"text height %.0f > %.0f for %@",size.height,NSHeight(field.bounds),field.stringValue);
            assert(ceil(size.height)<=NSHeight(field.bounds)+1);
        }
        if ([a isKindOfClass:LarkPlate.class] || [a isKindOfClass:LarkDragStrip.class] ||
            ([a isKindOfClass:LarkButton.class] && ((LarkButton *)a).style==Row)) checkLayout(a);
    }
}

static NSUInteger countProgramIcons(NSView *parent) {
    NSUInteger count = 0;
    for (NSView *child in parent.subviews) {
        if ([child isKindOfClass:NSImageView.class] && [(NSImageView *)child image]==NSApp.applicationIconImage) count++;
        else count += countProgramIcons(child);
    }
    return count;
}

static void checkPlacement(void) {
    for (NSValue *value in @[[NSValue valueWithRect:NSMakeRect(0,32,1728,1030)],
            [NSValue valueWithRect:NSMakeRect(-1440,-155,1440,880)]]) {
        NSRect safe = value.rectValue;
        NSRect guide = NSMakeRect(NSMinX(safe)+12,NSMinY(safe)+87,390,431);
        for (NSInteger x=0; x<=600; x+=600) {
            NSRect settings = NSMakeRect(NSMinX(safe)+x,NSMinY(safe)+15,780,720);
            NSRect positioned = besideSettings(guide,safe,settings);
            assert(NSContainsRect(safe,positioned) && !NSIntersectsRect(positioned,settings));
        }
        NSRect main = NSMakeRect(NSMinX(safe)+60,NSMinY(safe)+50,720,710);
        NSRect small = NSMakeRect(NSMinX(safe),NSMinY(safe),324,128);
        NSRect docked = besideSettings(small,safe,main);
        assert(NSMinX(docked)==NSMaxX(main)+12 && NSMaxY(docked)==NSMaxY(main)-100);
        main.origin.x = NSMaxX(safe)-NSWidth(main)-50;
        assert(NSMaxX(besideSettings(small,safe,main))==NSMinX(main)-12);
        assert(NSEqualRects(guide,besideSettings(guide,safe,NSZeroRect)));
        assert(NSContainsRect(safe,besideSettings(NSOffsetRect(guide,2400,-980),safe,safe)));
    }
}

@interface Fixture : LarkAssistant {
    int replies[7];
    NSMutableArray *calls;
    NSPasteboard *testBoard;
}
@property NSInteger mask;
@property NSInteger major;
@property NSRect settingsFrame;
@property NSInteger destination;
@property BOOL unavailablePane;
@property BOOL finished;
@property NSInteger prompts;
@property NSInteger menuOpens;
@end

@implementation Fixture
- (NSPasteboard *)clipboard { return testBoard; }
- (void)showProgramMenu:(id)sender { assert(page.menu.numberOfItems==3); self.menuOpens++; }
- (pid_t)settingsPID { return 0; }
- (NSInteger)status { return self.mask; }
- (NSInteger)version { return self.major; }
- (BOOL)openPane:(LarkStep)target { self.destination = target; return !self.unavailablePane; }
- (void)promptFor:(LarkStep)target { assert(target==step); self.prompts++; }
- (int)openDirectory:(NSSearchPathDirectory)dir {
    assert(!NSThread.isMainThread);
    NSArray *folders = @[@(NSDesktopDirectory),@(NSDocumentDirectory),@(NSDownloadsDirectory)];
    NSUInteger i = [folders indexOfObject:@(dir)];
    assert(i!=NSNotFound);
    [calls addObject:@(i)];
    return replies[i];
}
- (OSStatus)requestAutomation:(NSString *)bundle {
    assert(!NSThread.isMainThread);
    NSArray *targets = @[@"com.apple.finder",@"com.apple.systemevents",@"com.apple.Safari",@"com.google.Chrome"];
    NSUInteger i = [targets indexOfObject:bundle];
    assert(i!=NSNotFound);
    [calls addObject:@(i+3)];
    return replies[i+3];
}
- (void)finish:(id)sender { self.finished = YES; }
- (NSButton *)actionButton:(SEL)action {
    for (NSButton *b in page.subviews)
        if ([b isKindOfClass:NSButton.class] && b.action==action) return b;
    return nil;
}
- (NSButton *)box:(NSUInteger)i {
    for (NSButton *b in page.subviews)
        if ([b isKindOfClass:NSButton.class] && b.action==@selector(toggle:) && b.tag==i) return b;
    return nil;
}
- (LarkDragStrip *)source {
    for (NSView *v in page.subviews) if ([v isKindOfClass:LarkDragStrip.class]) return (LarkDragStrip *)v;
    return nil;
}
- (void)enter:(LarkStep)target {
    NSButton *row = (NSButton *)[page viewWithTag:target];
    assert(row && row.action==@selector(selectStep:) && row.accessibilityLabel.length);
    assert([row hitTest:NSMakePoint(NSMidX(row.frame),NSMidY(row.frame))]==row);
    [self selectStep:row];
    assert(step==target);
}

- (void)save:(NSString *)name {
    [page layoutSubtreeIfNeeded];
    checkLayout(page);
    if (!getenv("LARK_TEST_PREVIEW")) return;
    NSBitmapImageRep *bitmap = [page bitmapImageRepForCachingDisplayInRect:page.bounds];
    [page cacheDisplayInRect:page.bounds toBitmapImageRep:bitmap];
    NSString *dir = [NSString stringWithUTF8String:getenv("LARK_TEST_PREVIEW")];
    NSString *file = [dir stringByAppendingPathComponent:[name stringByAppendingString:@".png"]];
    assert([[bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:file atomically:YES]);
}

- (void)verifyDrag {
    LarkDragStrip *source = self.source;
    assert(source && [source acceptsFirstMouse:nil] && ![source mouseDownCanMoveWindow]);
    assert(!panel.isKeyWindow);
    assert(countProgramIcons(page)==1 && countProgramIcons(source)==1);
    // The visible hint, hand, icon and filename must all start the same drag.
    NSString *instruction = self.dragInstruction;
    assert([instruction containsString:[self listNameFor:step]] && ![instruction containsString:@"{list}"]);
    assert([source.accessibilityLabel containsString:[self listNameFor:step]]);
    BOOL hasCue = NO, hasInstruction = NO, visibleName = NO;
    for (NSView *view in source.subviews) {
        if (view.hidden) continue;
        NSPoint point = NSMakePoint(NSMidX(view.bounds),NSMidY(view.bounds));
        assert([page hitTest:[view convertPoint:point toView:page.superview]]==source);
        if ([view isKindOfClass:NSImageView.class]) {
            NSImage *image = ((NSImageView *)view).image;
            if (image==NSApp.applicationIconImage) {
                assert(NSWidth(view.frame)<=60 && NSMaxX(view.frame)<NSMidX(source.bounds));
            } else if (image.isValid && NSMinX(view.frame)>NSMidX(source.bounds)) hasCue = YES;
        }
        if ([view isKindOfClass:NSTextField.class]) {
            NSString *value = ((NSTextField *)view).stringValue;
            hasInstruction |= [value isEqual:instruction];
            visibleName |= [value isEqual:executable.lastPathComponent];
        }
    }
    assert(hasCue && hasInstruction && [source.accessibilityLabel containsString:instruction]);
    assert(visibleName && [source.accessibilityLabel containsString:executable.lastPathComponent]);
    assert([source hitTest:NSMakePoint(NSMidX(source.frame),NSMidY(source.frame))]==source);
    assert(!([source draggingSession:(NSDraggingSession *)source sourceOperationMaskForDraggingContext:NSDraggingContextOutsideApplication] &
        (NSDragOperationMove | NSDragOperationDelete)));
    assert([source draggingSession:(NSDraggingSession *)source sourceOperationMaskForDraggingContext:NSDraggingContextWithinApplication]==NSDragOperationNone);
    NSPasteboard *test = [NSPasteboard pasteboardWithUniqueName];
    assert([test writeObjects:@[[source dragItem].item]]);
    // Read the exported file URL from a separate process, as a drop target would.
    NSTask *reader = [[[NSTask alloc] init] autorelease];
    reader.executableURL = [NSURL fileURLWithPath:NSProcessInfo.processInfo.arguments.firstObject];
    reader.arguments = @[@"--receive", test.name, executable.path];
    assert([reader launchAndReturnError:nil]);
    [reader waitUntilExit];
    assert(reader.terminationStatus == 0);
    [test releaseGlobally];
}

- (void)exerciseGuide:(LarkStep)target {
    [self enter:target];
    assert(panel.isFloatingPanel && !panel.hidesOnDeactivate);
    assert(NSWidth(page.bounds)<=360 && NSHeight(page.bounds)<=150 && NSWidth(page.bounds)>=2*NSHeight(page.bounds));
    assert(![self actionButton:@selector(check:)] && [self actionButton:@selector(overview:)]);
    assert(self.destination==target && self.source && "The first visible program must be draggable without expanding anything");
    [self press:@"," flags:NSEventModifierFlagCommand];
    assert(self.destination==target && self.source);
    assert([pane(target) isEqual:target==Access ? @"Privacy_Accessibility" : @"Privacy_ScreenCapture"]);
    assert([[self listNameFor:step] isEqual:copy[target==Access ? @"Access27" : @"ScreenAudio"]]);
    assert(panel.styleMask & NSWindowStyleMaskNonactivatingPanel);
    assert(!countProgramIcons(mainPanel.contentView));
    [self save:target==Access ? @"access" : @"screen"];
    [self verifyDrag];
    LarkDragStrip *first = self.source;
    [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
    assert(self.source==first && [pageHint.stringValue isEqual:copy[@"Switch"]]);
    assert(![self actionButton:@selector(openSettings:)] && ![self actionButton:@selector(request:)] && ![self actionButton:@selector(reveal:)]);
    for (NSView *view in page.subviews)
        if ([view isKindOfClass:NSButton.class]) assert(view==[self actionButton:@selector(overview:)]);
    self.settingsFrame = NSOffsetRect(panel.frame,1600,0);
    [self beginDrag:self.source];
    assert(panel.alphaValue==1 && !panel.ignoresMouseEvents);
    self.settingsFrame = panel.frame;
    [self beginDrag:self.source];
    assert(panel.alphaValue==0 && panel.ignoresMouseEvents);
    [self.source draggingSession:(NSDraggingSession *)self.source endedAtPoint:NSZeroPoint operation:NSDragOperationNone];
    assert(panel.alphaValue==1 && !panel.ignoresMouseEvents);
    NSDate *end = [NSDate dateWithTimeIntervalSinceNow:1];
    while (dragging && end.timeIntervalSinceNow>0)
        [NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
    assert(!dragging);
    assert([notice isEqual:@"Cancelled"] && self.source && !(observed & target));
    [self save:@"cancelled"];
    [self didDrop:@(NSDragOperationCopy)];
    assert([notice isEqual:@"Confirm"] && self.source && !(observed & target));
    assert(NSWidth(page.bounds)>NSHeight(page.bounds));
    for (NSView *v in self.source.subviews)
        if ([v isKindOfClass:NSTextField.class]) assert(![[(NSTextField *)v stringValue] isEqual:self.dragInstruction]);
    [self save:@"authenticate"];
    [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
    assert([pageHint.stringValue isEqual:copy[@"Pending"]]);
    [self check:nil];
    assert(!(observed & target) && ![self actionButton:@selector(finish:)]);
    [self save:@"pending"];
    assert([self actionButton:@selector(check:)]);
    NSInteger menus = self.menuOpens;
    assert([self.source accessibilityPerformPress] && self.menuOpens==menus+1);
    [self press:@"/" flags:NSEventModifierFlagCommand];
    assert(self.menuOpens==menus+2);
    NSInteger before = self.prompts;
    [self request:nil];
    assert(self.prompts==before+1 && !(observed & target));
    [self overview:nil];
    assert([[self summaryFor:target] isEqual:copy[@"Unconfirmed"]]);
    [self enter:target];
    self.mask |= target;
    [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
    assert((observed & target) && !self.source && NSHeight(page.bounds)<160);
    [self save:target==Access ? @"access-granted" : @"granted"];
    NSButton *done = [self actionButton:@selector(finish:)];
    assert([done.title isEqual:copy[@"Done"]]);
    [done performClick:nil];
    assert(self.finished);
    self.finished = NO;
    [self overview:nil];
    self.destination = Overview;
    [self enter:target];
    assert(self.destination==Overview && !self.source);
    self.mask &= ~target;
    [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
    assert(!(observed & target) && self.source);
    self.mask |= target;
    [self check:nil];
    assert([self actionButton:@selector(finish:)]);
    [self overview:nil];
}

- (void)waitForBatch {
    NSDate *end = [NSDate dateWithTimeIntervalSinceNow:3];
    while (batch && end.timeIntervalSinceNow>0)
        [NSRunLoop.currentRunLoop runMode:NSDefaultRunLoopMode beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.01]];
    assert(!batch);
}

- (void)exerciseChoices:(LarkStep)target {
    [calls removeAllObjects];
    [self enter:target];
    NSUInteger first = choiceRange(target).location, last = NSMaxRange(choiceRange(target))-1;
    assert(!self.selection.count && !submit.enabled);
    [self save:target==Apps ? @"apps" : @"folders"];
    [[self box:first] performClick:nil];
    assert(self.selection.count==1 && submit.enabled);
    [self overview:nil];
    assert([[self summaryFor:target] containsString:copy[@"Selected"]] && [[self summaryFor:target] containsString:copy[@"Unchecked"]]);
    [self save:@"selected-overview"];
    [self enter:target];
    assert(self.selection.count==1 && "Back lost an unsubmitted permission selection");
    self.unavailablePane = YES;
    [self openSettings:nil];
    assert(failed && [pageHint.stringValue containsString:copy[@"Failed"]] && self.selection.count==1);
    self.unavailablePane = NO;
    [self openSettings:nil];
    assert(!failed && self.selection.count==1 && !calls.count);
    [[self box:last] performClick:nil];
    [self save:@"selected"];
    replies[first] = noErr;
    replies[last] = target==Apps ? procNotFound : EPERM;
    [self press:@"\r" flags:NSEventModifierFlagCommand];
    [self submit:nil];
    assert(batch.count==2 && ![self box:last].enabled && ![self actionButton:@selector(overview:)].enabled);
    [self save:@"checking"];
    [self waitForBatch];
    assert(([calls isEqual:@[@(first),@(last)]]));
    assert([self.selection containsIndex:last] && self.selection.count==1);
    assert([self box:first].state==NSControlStateValueOff && [self box:last].state==NSControlStateValueOn);
    assert([[self resultKey:last] isEqual:target==Apps ? @"NotRunning" : @"Denied"]);
    assert(submit.enabled && [submit.title containsString:copy[@"Retry"]]);
    [self save:target==Apps ? @"partial-apps" : @"partial-folders"];
    [self overview:nil];
    assert([[self summaryFor:target] hasPrefix:@"1/"]);
    [self enter:target];
    replies[last] = target==Apps ? errAEEventWouldRequireUserConsent : ENOENT;
    [self submit:nil];
    [self waitForBatch];
    assert(calls.count==3 && [calls.lastObject unsignedIntegerValue]==last);
    assert(results[last]==Unconfirmed && self.selection.count==1);
    [[self box:first+1] performClick:nil];
    replies[first+1] = noErr;
    [self submit:nil];
    [self stopAfterItem:[self actionButton:@selector(stopAfterItem:)]];
    [self waitForBatch];
    assert(calls.count==4 && [calls.lastObject unsignedIntegerValue]==first+1);
    assert(self.selection.count==1 && results[last]==Unconfirmed);
    replies[last] = noErr;
    [self submit:nil];
    [self waitForBatch];
    assert(calls.count==5 && !self.selection.count && [self actionButton:@selector(finish:)].enabled);
    [self save:target==Apps ? @"apps-done" : @"folders-done"];
    [self overview:nil];
}

- (void)press:(NSString *)key flags:(NSEventModifierFlags)flags {
    NSEvent *event = [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint modifierFlags:flags
        timestamp:0 windowNumber:panel.windowNumber context:nil characters:key charactersIgnoringModifiers:key isARepeat:NO keyCode:0];
    assert([page performKeyEquivalent:event]);
}

- (void)exerciseKeyboard:(BOOL)known {
    testBoard = [NSPasteboard pasteboardWithUniqueName];
    assert(([self actionButton:@selector(copyCommand:)]!=nil)==known);
    if (known) {
        [self press:@"c" flags:NSEventModifierFlagCommand];
        assert([[testBoard stringForType:NSPasteboardTypeString] isEqual:[executable.lastPathComponent stringByAppendingString:@" permissions setup"]]);
    }
    [self press:@"1" flags:NSEventModifierFlagCommand];
    assert(step==Access && self.source && !self.prompts);
    [testBoard clearContents];
    NSEvent *copyKey = [NSEvent keyEventWithType:NSEventTypeKeyDown location:NSZeroPoint modifierFlags:NSEventModifierFlagCommand
        timestamp:0 windowNumber:panel.windowNumber context:nil characters:@"c" charactersIgnoringModifiers:@"c" isARepeat:NO keyCode:8];
    assert(![page performKeyEquivalent:copyKey]);
    assert(![testBoard stringForType:NSPasteboardTypeString]);
    [self press:@"r" flags:NSEventModifierFlagCommand];
    assert(self.prompts==1 && !(observed & Access));
    [self press:@"\r" flags:0];
    assert([notice isEqual:@"Pending"]);
    [self press:@"\033" flags:0];
    assert(step==Overview);
    [self press:@"3" flags:NSEventModifierFlagCommand];
    [self press:@"2" flags:NSEventModifierFlagCommand];
    assert(step==Folders && [chosen containsIndex:1] && !calls.count);
    [self press:@"2" flags:NSEventModifierFlagCommand];
    assert(!self.selection.count && !submit.enabled);
    [self press:@"\033" flags:0];
    assert(step==Overview);
    [testBoard releaseGlobally];
    testBoard = nil;
}

- (void)exercise {
    checkPlacement();
    calls = [NSMutableArray new];
    self.major = 27;
    [self overview:nil];
    [self save:@"overview"];
    NSString *name = executable.lastPathComponent;
    BOOL known = [name isEqual:@"cc-connect-next"] || [name isEqual:@"codex-on-lark"];
    BOOL retryFound = NO;
    for (NSTextField *field in page.subviews) {
        if ([field isKindOfClass:NSTextField.class] && field.selectable) {
            assert([field.stringValue isEqual:[name stringByAppendingString:@" permissions setup"]]);
            retryFound = YES;
        }
    }
    assert(known == retryFound);
    assert([pageHint.stringValue isEqual:copy[[name isEqual:@"cc-connect-next"] ? @"LegacyIntro" : @"Intro"]]);
    NSButton *later = [self actionButton:@selector(finish:)];
    assert([later.title isEqual:copy[@"Later"]] && [later.keyEquivalent isEqual:@"\033"]);
    [later performClick:nil];
    assert(self.finished && self.destination==Overview);
    self.finished = NO;
    [self exerciseKeyboard:known];
    self.unavailablePane = YES;
    [self enter:Access];
    assert(failed && [self actionButton:@selector(openSettings:)]);
    [self save:@"open-failed"];
    self.unavailablePane = NO;
    [self openSettings:self];
    assert(!failed);
    [self overview:nil];
    for (NSNumber *version in @[@12,@13,@14,@15,@26,@27]) {
        self.major = version.integerValue;
        [self enter:Screen];
        assert(self.source);
        assert([[self listNameFor:step] isEqual:copy[self.major<14 ? @"Screen" : @"ScreenAudio"]]);
        assert([pageHint.stringValue isEqual:copy[self.major<13 ? @"Tick" : @"Switch"]]);
        [self save:[@"mac-" stringByAppendingString:version.stringValue]];
        [self overview:nil];
    }
    [self exerciseGuide:Access];
    [self exerciseGuide:Screen];
    [self exerciseChoices:Folders];
    [self exerciseChoices:Apps];
    [self save:@"complete"];
    [self enter:Apps];
    [self openSettings:nil];
    [self windowDidResignKey:[NSNotification notificationWithName:NSWindowDidResignKeyNotification object:panel]];
    [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
    assert(!self.selection.count && calls.count==5 && [pageHint.stringValue isEqual:copy[@"Recheck"]]);
    assert([[self summaryFor:Apps] isEqual:copy[@"Unconfirmed"]]);
    [self save:@"recheck"];
    [[self box:5] performClick:nil];
    replies[5] = errAEEventNotPermitted;
    [self submit:nil];
    [self waitForBatch];
    assert(calls.count==6 && [calls.lastObject isEqual:@5] && results[5]==Blocked);
    [self overview:nil];
    [self enter:Folders];
    assert(!self.selection.count && [chosen containsIndex:5]);
    [[self box:1] performClick:nil];
    replies[1] = EACCES;
    [self submit:nil];
    [self waitForBatch];
    assert(calls.count==7 && [calls.lastObject isEqual:@1] && results[1]==Blocked);
    [calls release];
}
@end

int main(int argc, const char **argv) {
    @autoreleasepool {
        if (argc == 4 && strcmp(argv[1], "--receive")==0) {
            NSPasteboard *board = [NSPasteboard pasteboardWithName:[NSString stringWithUTF8String:argv[2]]];
            NSArray *items = board.pasteboardItems;
            assert(items.count == 1);
            NSString *value = [items.firstObject stringForType:NSPasteboardTypeFileURL];
            NSURL *file = [NSURL URLWithString:value];
            assert(file.isFileURL && [file.path isEqual:[NSString stringWithUTF8String:argv[3]]]);
            assert([NSFileManager.defaultManager isExecutableFileAtPath:file.path]);
            return 0;
        }
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyProhibited];
        NSImage *logo = [[[NSImage alloc] initWithContentsOfFile:@"a7.png"] autorelease];
        assert(logo.isValid);
        NSApp.applicationIconImage = logo;
        [NSApp finishLaunching];
        NSApp.appearance = [NSAppearance appearanceNamed:getenv("LARK_TEST_DARK") ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
        NSData *input = [NSFileHandle.fileHandleWithStandardInput readDataToEndOfFile];
        NSDictionary *strings = [NSJSONSerialization JSONObjectWithData:input options:0 error:nil];
        assert(strings.count);
        NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:argc>1 ? argv[1] : argv[0]]];
        Fixture *fixture = [[Fixture alloc] initWithURL:url labels:strings];
        [fixture exercise];
        [fixture release];
    }
    return 0;
}
