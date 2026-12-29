// This fixture runs offscreen, with no system settings, TCC probes or grants.
#import "../panel_darwin.m"
#include <assert.h>

@interface Fixture : LarkAssistant
@property NSInteger mask;
@property NSInteger destination;
@property BOOL unavailablePane;
@property BOOL finished;
@end

@implementation Fixture
- (NSInteger)status { return self.mask; }
- (BOOL)openPane:(LarkStep)target { self.destination = target; return !self.unavailablePane; }

- (void)finish:(id)sender { self.finished = YES; }
- (NSButton *)actionButton:(SEL)action {
    for (NSButton *b in page.subviews)
        if ([b isKindOfClass:NSButton.class] && b.action==action) return b;
    return nil;
}

- (void)save:(NSString *)name {
    for (NSView *a in page.subviews) {
        if (![a isKindOfClass:NSButton.class]) continue;
        assert(NSContainsRect(page.bounds,a.frame));
        assert(((NSButton *)a).title.length);
        for (NSView *b in page.subviews) {
            if (a!=b && [b isKindOfClass:NSButton.class])
                assert(!NSIntersectsRect(a.frame,b.frame));
        }
    }
    if (!getenv("LARK_TEST_PREVIEW")) return;
    [page layoutSubtreeIfNeeded];
    NSBitmapImageRep *bitmap = [page bitmapImageRepForCachingDisplayInRect:page.bounds];
    [page cacheDisplayInRect:page.bounds toBitmapImageRep:bitmap];
    NSString *dir = [NSString stringWithUTF8String:getenv("LARK_TEST_PREVIEW")];
    NSString *file = [dir stringByAppendingPathComponent:[name stringByAppendingString:@".png"]];
    [[bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:file atomically:YES];
}

- (void)exercise {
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
    [self overview:nil];
    self.unavailablePane = YES;
    [self selectStep:(NSButton *)[page viewWithTag:Access]];
    assert(failed);
    [self save:@"open-failed"];
    self.unavailablePane = NO;
    [self openSettings:nil];
    assert(!failed);
    [self overview:nil];
    for (LarkStep target=Access; target<=Apps; target++) {
        NSButton *button = (NSButton *)[page viewWithTag:target];
        assert(button && button.action == @selector(selectStep:));
        [self selectStep:button];
        if (target==Access || target==Screen) {
            assert(panel.level==NSFloatingWindowLevel && !panel.hidesOnDeactivate);
            assert(self.destination==target);
            assert([pane(target) isEqual:target==Access ? @"Privacy_Accessibility" : @"Privacy_ScreenCapture"]);
            [self save:target==Access ? @"drag" : @"screen"];
            LarkDragStrip *source = nil;
            for (NSView *v in page.subviews) if ([v isKindOfClass:LarkDragStrip.class]) source=(LarkDragStrip *)v;
            assert(source && [source acceptsFirstMouse:nil]);
            BOOL visibleName = NO;
            for (NSTextField *field in source.subviews)
                if ([field isKindOfClass:NSTextField.class] && [field.stringValue isEqual:executable.lastPathComponent])
                    visibleName = YES;
            assert(visibleName && [source.accessibilityLabel containsString:executable.lastPathComponent]);
            assert([source hitTest:NSMakePoint(58,182)]==source);
            assert(!([source draggingSession:(NSDraggingSession *)source sourceOperationMaskForDraggingContext:NSDraggingContextOutsideApplication] & (NSDragOperationMove | NSDragOperationDelete)));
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
            [self didDrop:@(NSDragOperationNone)];
            assert(!checked);
            [self didDrop:@(NSDragOperationCopy)];
            assert(checked && !(observed & target));
            [self save:@"pending"];
            [self alternative:nil];
            [self save:@"alternative"];
            self.mask |= target;
            [self windowDidBecomeKey:[NSNotification notificationWithName:NSWindowDidBecomeKeyNotification object:panel]];
            assert(observed & target);
            [self save:target == Access ? @"access-granted" : @"granted"];
            NSButton *done = [self actionButton:@selector(finish:)];
            assert([done.title isEqual:copy[@"Done"]]);
            [done performClick:nil];
            assert(self.finished);
            self.finished = NO;
        } else {
            assert(panel.level==NSNormalWindowLevel && !self.selection.count);
            [self save:target==Apps ? @"apps" : @"folders"];
            for (NSButton *b in page.subviews) if ([b isKindOfClass:NSButton.class] && b.action==@selector(toggle:)) {
                b.state = NSControlStateValueOn;
                [self toggle:b];
                break;
            }
            assert(self.selection.count==1 && [(NSButton *)page.subviews.lastObject isEnabled]);
            self.unavailablePane = YES;
            [self openSettings:nil];
            assert([pageHint.stringValue isEqual:copy[@"Failed"]] && self.selection.count==1);
            self.unavailablePane = NO;
            [self openSettings:nil];
            assert(![pageHint.stringValue isEqual:copy[@"Failed"]] && self.selection.count==1);
            [attempted addIndex:target==Apps ? 6 : 0];
            if (target==Apps) [closedApps addIndex:6];
            [self choices:target];
            assert(!self.selection.count);
            [self save:target==Apps ? @"closed" : @"denied"];
            assert(![(NSButton *)page.subviews.lastObject isEnabled]);
            [attempted addIndex:target==Apps ? 3 : 1];
            [allowed addIndex:target==Apps ? 3 : 1];
            [self choices:target];
            assert(!self.selection.count);
            [self save:target==Apps ? @"partial-apps" : @"partial-folders"];
            assert([self actionButton:@selector(finish:)].enabled);
            for (NSButton *b in page.subviews) {
                if ([b isKindOfClass:NSButton.class] && b.action==@selector(toggle:) && b.enabled) {
                    b.state = NSControlStateValueOn;
                    [self toggle:b];
                    assert([self actionButton:@selector(submit:)].enabled && self.selection.count==1);
                    break;
                }
            }
        }
        [self overview:nil];
    }
    [self save:@"complete"];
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
