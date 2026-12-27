//go:build darwin && cgo

package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit -framework Quartz
#include <stdlib.h>
#import <AppKit/AppKit.h>
#import <Quartz/Quartz.h>

@interface TackQuickLook : NSObject <QLPreviewPanelDataSource>
@property(retain) NSURL *file;
@end

@implementation TackQuickLook
- (NSInteger)numberOfPreviewItemsInPreviewPanel:(QLPreviewPanel *)panel {
	return self.file == nil ? 0 : 1;
}
- (id<QLPreviewItem>)previewPanel:(QLPreviewPanel *)panel previewItemAtIndex:(NSInteger)i {
	return self.file;
}
@end

static void tack_quick_look(const char *path) {
	NSString *p = [[NSString alloc] initWithUTF8String:path]; // released on the main queue
	dispatch_async(dispatch_get_main_queue(), ^{
		static TackQuickLook *source; // the panel doesn't retain it
		if (source == nil) {
			source = [[TackQuickLook alloc] init];
		}
		source.file = p == nil ? nil : [NSURL fileURLWithPath:p];
		[p release];
		QLPreviewPanel *panel = [QLPreviewPanel sharedPreviewPanel];
		panel.dataSource = source;
		[panel reloadData];
		[panel makeKeyAndOrderFront:nil];
	});
}
*/
import "C"

import "unsafe"

// HasQuickLook is whether QuickLook shows anything here.
const HasQuickLook = true

// QuickLook shows a file in the system's preview panel. Any goroutine; it
// returns at once.
func QuickLook(path string) {
	cs := C.CString(path)
	defer C.free(unsafe.Pointer(cs))
	C.tack_quick_look(cs)
}
