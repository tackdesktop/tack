//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <objc/runtime.h>
#include "_cgo_export.h"
#include "quick_darwin.h"

// The menu bar icon and the Dock icon's menu (quick.go). Main thread, but
// for the functions Go calls, which hand over.

@interface ClackQuickTarget : NSObject
@end

@implementation ClackQuickTarget
- (void)clackQuick:(NSMenuItem *)sender {
	clackQuickChoose((int)sender.tag);
}
@end

static ClackQuickTarget *quickTarget;
static NSStatusItem *statusItem;
static NSMenu *dockMenu;

static void fill(NSMenu *m, NSArray *list) {
	m.autoenablesItems = NO;
	for (NSDictionary *d in list) {
		if ([d[@"sep"] boolValue]) {
			[m addItem:[NSMenuItem separatorItem]];
			continue;
		}
		NSString *title = d[@"title"] ?: @"";
		if ([d[@"header"] boolValue]) {
			if (@available(macOS 14.0, *)) {
				[m addItem:[NSMenuItem sectionHeaderWithTitle:title]];
			} else {
				NSMenuItem *h = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
				h.enabled = NO;
				[m addItem:h];
			}
			continue;
		}
		NSMenuItem *it = [[NSMenuItem alloc] initWithTitle:title action:nil keyEquivalent:@""];
		NSArray *sub = d[@"sub"];
		if (sub.count > 0) {
			it.submenu = [[NSMenu alloc] initWithTitle:title];
			fill(it.submenu, sub);
		} else {
			it.action = @selector(clackQuick:);
			it.target = quickTarget;
			it.tag = [d[@"id"] integerValue];
		}
		it.enabled = ![d[@"disabled"] boolValue] && (sub.count > 0 || it.tag != 0);
		it.state = [d[@"checked"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
		[m addItem:it];
	}
}

static NSMenu *menuOf(const char *spec) {
	if (quickTarget == nil) {
		quickTarget = [ClackQuickTarget new];
	}
	NSData *raw = [NSData dataWithBytes:spec length:strlen(spec)];
	NSArray *list = [NSJSONSerialization JSONObjectWithData:raw options:0 error:nil];
	NSMenu *m = [[NSMenu alloc] initWithTitle:@""];
	if ([list isKindOfClass:[NSArray class]]) {
		fill(m, list);
	}
	return m;
}

// mark is the app's mark in one color, which macOS paints for the menu
// bar's background (assets/tackicon/tack-small.svg).
static NSImage *mark(void) {
	NSImage *im = [NSImage imageWithSize:NSMakeSize(18, 18) flipped:YES drawingHandler:^BOOL(NSRect r) {
		NSAffineTransform *t = [NSAffineTransform transform];
		[t translateXBy:9 yBy:9];
		[t scaleBy:15.0 / 604.0];
		[t translateXBy:-512 yBy:-509];
		[t concat];
		[[NSColor blackColor] set];
		NSBezierPath *p = [NSBezierPath bezierPath];
		p.lineWidth = 168;
		p.lineCapStyle = NSLineCapStyleRound;
		[p moveToPoint:NSMakePoint(298, 300)];
		[p lineToPoint:NSMakePoint(449, 300)];
		[p moveToPoint:NSMakePoint(671, 300)];
		[p lineToPoint:NSMakePoint(726, 300)];
		[p moveToPoint:NSMakePoint(449, 514)];
		[p lineToPoint:NSMakePoint(449, 718)];
		[p stroke];
		[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(671 - 84, 514 - 84, 168, 168)] fill];
		return YES;
	}];
	im.template = YES;
	return im;
}

void clack_quick_status(const char *label, const char *tip, const char *spec) {
	NSString *l = [NSString stringWithUTF8String:label], *t = [NSString stringWithUTF8String:tip];
	NSString *s = [NSString stringWithUTF8String:spec];
	dispatch_async(dispatch_get_main_queue(), ^{
		if (statusItem == nil) {
			statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
			statusItem.autosaveName = @"tack"; // where the person dragged it
			statusItem.button.image = mark();
		}
		statusItem.button.imagePosition = l.length > 0 ? NSImageLeft : NSImageOnly;
		statusItem.button.title = l;
		statusItem.button.toolTip = t;
		statusItem.button.accessibilityLabel = t;
		statusItem.menu = menuOf(s.UTF8String);
	});
}

void clack_quick_hide(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		if (statusItem != nil) {
			[[NSStatusBar systemStatusBar] removeStatusItem:statusItem];
			statusItem = nil;
		}
	});
}

static NSMenu *dockMenuOf(id self, SEL cmd, NSApplication *app) { return dockMenu; }

void clack_quick_dock(const char *spec) {
	NSString *s = [NSString stringWithUTF8String:spec];
	dispatch_async(dispatch_get_main_queue(), ^{
		dockMenu = menuOf(s.UTF8String);
		id del = [NSApp delegate]; // Gio's has no Dock menu
		SEL sel = @selector(applicationDockMenu:);
		if (del != nil && ![del respondsToSelector:sel]) {
			class_addMethod([del class], sel, (IMP)dockMenuOf, "@@:@");
		}
	});
}

static void dumpQuick(NSMutableString *out, NSMenu *m, int depth) {
	for (NSMenuItem *it in m.itemArray) {
		for (int i = 0; i < depth; i++) {
			[out appendString:@"\t"];
		}
		if (it.isSeparatorItem) {
			[out appendString:@"---\n"];
			continue;
		}
		[out appendFormat:@"%@%@%@\n", it.title, it.enabled ? @"" : @" (off)", it.state == NSControlStateValueOn ? @" (on)" : @""];
		if (it.submenu != nil) {
			dumpQuick(out, it.submenu, depth + 1);
		}
	}
}

char *clack_quick_dump(const char *spec) {
	NSMutableString *out = [NSMutableString string];
	dumpQuick(out, menuOf(spec), 0);
	return strdup(out.UTF8String);
}
