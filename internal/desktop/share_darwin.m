//go:build darwin && cgo

#import <AppKit/AppKit.h>
#include "_cgo_export.h"

// The app's entry in other apps' Services menu (NSServices in Info.plist).
@interface TackShare : NSObject
@end

@implementation TackShare
- (void)shareWithTack:(NSPasteboard *)pb userData:(NSString *)data error:(NSString **)error {
	NSArray<NSURL *> *files = [pb readObjectsForClasses:@[ [NSURL class] ] options:@{NSPasteboardURLReadingFileURLsOnlyKey : @YES}];
	if (files.count > 0) {
		for (NSURL *u in files) {
			if (u.path != nil) {
				goTackShare(NULL, (char *)u.path.UTF8String);
			}
		}
		return;
	}
	NSString *s = [pb stringForType:NSPasteboardTypeString];
	if (s.length > 0) {
		goTackShare((char *)s.UTF8String, NULL);
	}
}
@end

void tack_share_on(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		static TackShare *share; // NSApp doesn't retain it
		if (share == nil) {
			share = [[TackShare alloc] init];
			[NSApp setServicesProvider:share];
			NSUpdateDynamicServices(); // the menu, after an update moved the app
		}
	});
}
