// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios

// Clack patch (CLACK_PATCHES.md §75): what is in a window, for VoiceOver. The
// window is one view to AppKit; each thing in it is an element under that view,
// and keeps its element while it is there, which is where the reader's cursor is.

#import <AppKit/AppKit.h>
#import <objc/runtime.h>

#include "_cgo_export.h"

@interface GioAccessItem : NSAccessibilityElement
@property int number;
@property (weak) NSView *view;
@property NSRect inView; // from its top left
@property BOOL focused;
@property BOOL stepped; // a slider that the reader has just moved
@end

id gio_accessFocused(NSView *view);

static int pressAccess(GioAccessItem *it, int second) {
	NSView *view = it.view;
	if (view == nil) {
		return 0;
	}
	return gio_onAccessPress([[view valueForKey:@"handle"] unsignedLongValue], it.number, second);
}

static BOOL stepAccess(GioAccessItem *it, int up) {
	NSView *view = it.view;
	if (view == nil) {
		return NO;
	}
	it.stepped = YES;
	return gio_onAccessStep([[view valueForKey:@"handle"] unsignedLongValue], it.number, up) != 0;
}

@implementation GioAccessItem
- (NSRect)accessibilityFrame {
	NSView *view = self.view;
	if (view.window == nil) {
		return NSZeroRect;
	}
	NSRect r = self.inView;
	if (!view.isFlipped) { // AppKit counts from the bottom
		r.origin.y = NSHeight(view.bounds) - NSMaxY(r);
	}
	return [view.window convertRectToScreen:[view convertRect:r toView:nil]];
}
- (BOOL)isAccessibilitySelectorAllowed:(SEL)what {
	BOOL slides = [self.accessibilityRole isEqualToString:NSAccessibilitySliderRole];
	if (what == @selector(accessibilityPerformPress) && (slides || [self.accessibilityRole isEqualToString:NSAccessibilityStaticTextRole])) {
		return NO;
	}
	if ((what == @selector(accessibilityPerformIncrement) || what == @selector(accessibilityPerformDecrement)) && !slides) {
		return NO;
	}
	return [super isAccessibilitySelectorAllowed:what];
}
- (BOOL)accessibilityPerformPress {
	return pressAccess(self, 0) != 0;
}
- (BOOL)accessibilityPerformIncrement {
	return stepAccess(self, 1);
}
- (BOOL)accessibilityPerformDecrement {
	return stepAccess(self, 0);
}
- (BOOL)accessibilityPerformShowMenu {
	return pressAccess(self, 1) != 0;
}
- (BOOL)isAccessibilityFocused {
	return self.focused && gio_accessFocused(self.view) == self;
}
- (void)setAccessibilityFocused:(BOOL)on {
	if (on && !self.focused && [self.accessibilityRole isEqualToString:NSAccessibilityTextAreaRole]) {
		pressAccess(self, 0);
	}
}
@end

static char accessKey, accessListKey;

static NSMutableDictionary<NSNumber *, GioAccessItem *> *accessItems(NSView *view) {
	return objc_getAssociatedObject(view, &accessKey);
}

// gio_accessChildren is nil for a view nobody reads.
NSArray *gio_accessChildren(NSView *view) {
	return objc_getAssociatedObject(view, &accessListKey);
}

// gio_accessFocused is what the keys are on: a suggestion before the field it is for.
id gio_accessFocused(NSView *view) {
	GioAccessItem *field = nil;
	for (GioAccessItem *it in gio_accessChildren(view)) {
		if (!it.focused) {
			continue;
		}
		if (![it.accessibilityRole isEqualToString:NSAccessibilityTextAreaRole]) {
			return it;
		}
		field = it;
	}
	return field;
}

// gio_accessAt is the smallest thing at a point of the screen.
id gio_accessAt(NSView *view, NSPoint p) {
	GioAccessItem *best = nil;
	CGFloat least = 0;
	for (GioAccessItem *it in gio_accessChildren(view)) {
		CGFloat size = it.inView.size.width * it.inView.size.height;
		if (NSPointInRect(p, it.accessibilityFrame) && (best == nil || size < least)) {
			best = it;
			least = size;
		}
	}
	return best;
}

static NSString *accessText(const char *s) {
	NSString *t = s == NULL ? nil : [NSString stringWithUTF8String:s];
	return t.length > 0 ? t : nil;
}

void gio_setAccess(CFTypeRef viewRef, gio_access_item *items, int n) {
	@autoreleasepool {
		NSView *view = (__bridge NSView *)viewRef;
		NSMutableDictionary *had = accessItems(view);
		NSMutableDictionary *now = [NSMutableDictionary dictionaryWithCapacity:n];
		NSMutableArray *list = [NSMutableArray arrayWithCapacity:n];
		GioAccessItem *written = nil, *renamed = nil;
		id before = gio_accessFocused(view);
		BOOL same = had != nil && had.count == (NSUInteger)n;
		for (int i = 0; i < n; i++) {
			gio_access_item *s = &items[i];
			NSNumber *key = @(s->id);
			GioAccessItem *it = had[key];
			if (it == nil) {
				same = NO;
				it = [[GioAccessItem alloc] init];
				it.number = s->id;
				it.view = view;
				it.accessibilityParent = view;
			}
			switch (s->role) {
			case 1:
				it.accessibilityRole = NSAccessibilityButtonRole;
				break;
			case 2:
				it.accessibilityRole = NSAccessibilityTextAreaRole;
				break;
			case 3:
				it.accessibilityRole = NSAccessibilityCheckBoxRole;
				break;
			case 4:
				it.accessibilityRole = NSAccessibilityRadioButtonRole;
				break;
			case 5:
				it.accessibilityRole = NSAccessibilitySliderRole;
				break;
			default:
				it.accessibilityRole = NSAccessibilityStaticTextRole;
			}
			NSString *name = accessText(s->name), *value = accessText(s->value);
			if (s->role == 0) { // a text is what it says
				it.accessibilityValue = name;
			} else {
				if (it.accessibilityLabel != nil && ![it.accessibilityLabel isEqualToString:name ?: @""]) {
					renamed = it;
				}
				it.accessibilityLabel = name;
				id says = nil; // a button has none
				if (s->role == 2 || s->role == 5) {
					says = value ?: @"";
				} else if (s->role > 2) {
					says = @(s->on);
				}
				if (says != nil && it.accessibilityValue != nil && ![says isEqual:it.accessibilityValue] && (s->role != 5 || it.stepped)) {
					written = it; // what plays moves its slider too, and doesn't have it said
					it.stepped = NO;
				}
				it.accessibilityValue = says;
			}
			it.accessibilityHelp = accessText(s->help);
			it.accessibilitySelected = s->selected != 0;
			it.accessibilityEnabled = s->disabled == 0;
			it.inView = NSMakeRect(s->x, s->y, s->w, s->h);
			it.focused = s->focused != 0;
			now[key] = it;
			[list addObject:it];
		}
		objc_setAssociatedObject(view, &accessKey, now, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
		objc_setAssociatedObject(view, &accessListKey, list, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
		if (!same) {
			NSAccessibilityPostNotification(view, NSAccessibilityLayoutChangedNotification);
		}
		if (renamed != nil) { // "Mute" that is now "Unmute"
			NSAccessibilityPostNotification(renamed, NSAccessibilityTitleChangedNotification);
		}
		if (written != nil) {
			NSAccessibilityPostNotification(written, NSAccessibilityValueChangedNotification);
		}
		id after = gio_accessFocused(view);
		if (after != nil && after != before) {
			NSAccessibilityPostNotification(after, NSAccessibilityFocusedUIElementChangedNotification);
		}
	}
}

void gio_clearAccess(CFTypeRef viewRef) {
	@autoreleasepool {
		NSView *view = (__bridge NSView *)viewRef;
		objc_setAssociatedObject(view, &accessKey, nil, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
		objc_setAssociatedObject(view, &accessListKey, nil, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
	}
}

void gio_announceAccess(char *text) {
	@autoreleasepool {
		NSString *says = accessText(text);
		id from = NSApp.keyWindow ?: NSApp.mainWindow;
		if (says != nil && from != nil) {
			NSAccessibilityPostNotificationWithUserInfo(from, NSAccessibilityAnnouncementRequestedNotification, @{
				NSAccessibilityAnnouncementKey: says,
				NSAccessibilityPriorityKey: @(NSAccessibilityPriorityMedium),
			});
		}
	}
}

@interface GioAccessWatcher : NSObject
@end

@implementation GioAccessWatcher
- (void)observeValueForKeyPath:(NSString *)path ofObject:(id)object change:(NSDictionary *)change context:(void *)context {
	dispatch_async(dispatch_get_main_queue(), ^{
		gio_onAccessChanged([NSWorkspace sharedWorkspace].voiceOverEnabled ? 1 : 0);
	});
}
@end

static GioAccessWatcher *accessWatcher;

// gio_watchAccess reports whether VoiceOver is on, and follows it.
int gio_watchAccess(void) {
	@autoreleasepool {
		NSWorkspace *ws = [NSWorkspace sharedWorkspace];
		if (accessWatcher == nil) {
			accessWatcher = [[GioAccessWatcher alloc] init];
			[ws addObserver:accessWatcher forKeyPath:@"voiceOverEnabled" options:0 context:NULL];
		}
		return ws.voiceOverEnabled ? 1 : 0;
	}
}
