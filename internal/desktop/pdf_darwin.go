package desktop

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework Quartz
#include <stdlib.h>
#include <string.h>
#import <Foundation/Foundation.h>
#import <Quartz/Quartz.h>

// The first pages of a PDF as text, until limit letters: malloc'd, or NULL
// when it can't be read.
static char *tackPDFText(const void *data, size_t n, int limit) {
	@autoreleasepool {
		PDFDocument *doc = [[[PDFDocument alloc] initWithData:[NSData dataWithBytes:data length:n]] autorelease];
		if (doc == nil || [doc isLocked]) {
			return NULL;
		}
		NSMutableString *out = [NSMutableString string];
		for (NSUInteger i = 0; i < [doc pageCount] && [out length] < (NSUInteger)limit; i++) {
			@autoreleasepool {
				NSString *s = [[doc pageAtIndex:i] string];
				if (s != nil) {
					[out appendString:s];
					[out appendString:@"\n"];
				}
			}
		}
		const char *u = [out UTF8String];
		return u == NULL ? NULL : strdup(u);
	}
}
*/
import "C"

import "unsafe"

// PDFText is the text of a PDF, about limit letters of it at most; ok is
// false when it can't be read here, or has a password.
func PDFText(data []byte, limit int) (text string, ok bool) {
	if len(data) == 0 {
		return "", false
	}
	c := C.tackPDFText(unsafe.Pointer(&data[0]), C.size_t(len(data)), C.int(limit))
	if c == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(c))
	return C.GoString(c), true
}
