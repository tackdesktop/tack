//go:build darwin && cgo

// Pictures of a video that is in memory, at given moments: AVAssetImageGenerator over an
// asset whose bytes come from there.

#import <AVFoundation/AVFoundation.h>
#include <stdint.h>
#include <stdlib.h>

@interface ClackStills : NSObject <AVAssetResourceLoaderDelegate> {
@public
	const uint8_t *_data; // the caller's, until _over
	int64_t _size;
	NSString *_uti;
	dispatch_queue_t _q;
	BOOL _over;
}
@end

@implementation ClackStills

// feed answers a piece at a time, so that what is no longer wanted can be called off.
- (void)feed:(AVAssetResourceLoadingRequest *)req {
	if (_over || req.cancelled || req.finished) {
		return;
	}
	AVAssetResourceLoadingDataRequest *dr = req.dataRequest;
	int64_t end = dr.requestsAllDataToEndOfResource ? _size : MIN(_size, dr.requestedOffset + (int64_t)dr.requestedLength);
	int64_t at = dr.currentOffset;
	if (at >= 0 && at < end) {
		int64_t n = MIN(end - at, 1 << 20);
		[dr respondWithData:[NSData dataWithBytes:_data + at length:(NSUInteger)n]];
		at += n;
	}
	if (at < 0 || at >= end) {
		[req finishLoading];
		return;
	}
	dispatch_async(_q, ^{ [self feed:req]; });
}

- (BOOL)resourceLoader:(AVAssetResourceLoader *)loader shouldWaitForLoadingOfRequestedResource:(AVAssetResourceLoadingRequest *)req {
	if (_over) {
		return NO;
	}
	AVAssetResourceLoadingContentInformationRequest *ci = req.contentInformationRequest;
	if (ci != nil) {
		ci.contentType = _uti;
		ci.contentLength = _size;
		ci.byteRangeAccessSupported = YES;
	}
	if (req.dataRequest == nil) {
		[req finishLoading];
		return YES;
	}
	[self feed:req];
	return YES;
}

@end

static void *pixels(CGImageRef img, int *w, int *h) {
	size_t iw = CGImageGetWidth(img), ih = CGImageGetHeight(img);
	if (iw == 0 || ih == 0 || iw > 1 << 14 || ih > 1 << 14) {
		return NULL;
	}
	void *p = calloc(ih, iw * 4);
	if (p == NULL) {
		return NULL;
	}
	CGBitmapInfo how = (CGBitmapInfo)kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big;
	CGColorSpaceRef its = CGImageGetColorSpace(img); // the numbers as they are, which is how the player shows them
	CGContextRef c = its != NULL && CGColorSpaceGetModel(its) == kCGColorSpaceModelRGB ? CGBitmapContextCreate(p, iw, ih, 8, iw * 4, its, how) : NULL;
	if (c == NULL) {
		CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		c = CGBitmapContextCreate(p, iw, ih, 8, iw * 4, cs, how);
		CGColorSpaceRelease(cs);
	}
	if (c == NULL) {
		free(p);
		return NULL;
	}
	CGContextDrawImage(c, CGRectMake(0, 0, iw, ih), img);
	CGContextRelease(c);
	*w = (int)iw;
	*h = (int)ih;
	return p;
}

int clack_stills(const void *data, int64_t n, const char *uti, const double *at, int count, int most, int exact, void **out, int *w, int *h) {
	int got = 0;
	@autoreleasepool {
		NSURL *u = [NSURL URLWithString:@"clack-media://clip/video"];
		if (![u.scheme isEqualToString:@"clack-media"]) {
			return 0; // AVFoundation is never given a URL it would fetch itself
		}
		ClackStills *s = [ClackStills new];
		s->_data = data;
		s->_size = n;
		s->_uti = [NSString stringWithUTF8String:uti];
		s->_q = dispatch_queue_create("clack.stills", DISPATCH_QUEUE_SERIAL);
		AVURLAsset *a = [AVURLAsset URLAssetWithURL:u options:nil];
		[a.resourceLoader setDelegate:s queue:s->_q];
		AVAssetImageGenerator *g = [AVAssetImageGenerator assetImageGeneratorWithAsset:a];
		g.appliesPreferredTrackTransform = YES;
		if (most > 0) {
			g.maximumSize = CGSizeMake(most, most);
		}
		for (int i = 0; i < count; i++) {
			CMTime t = CMTimeMakeWithSeconds(at[i], 600);
			for (int again = 0; again < 2 && out[i] == NULL; again++) { // past the last picture there is that one
				g.requestedTimeToleranceBefore = again ? kCMTimePositiveInfinity : exact ? kCMTimeZero : CMTimeMakeWithSeconds(1, 600);
				g.requestedTimeToleranceAfter = exact ? kCMTimeZero : CMTimeMakeWithSeconds(1, 600);
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
				CGImageRef img = [g copyCGImageAtTime:t actualTime:NULL error:NULL];
#pragma clang diagnostic pop
				if (img != NULL) {
					out[i] = pixels(img, &w[i], &h[i]);
					CGImageRelease(img);
				}
			}
			got += out[i] != NULL;
		}
		[g cancelAllCGImageGeneration];
		dispatch_sync(s->_q, ^{ s->_over = YES; }); // from here on nobody reads data
		[a.resourceLoader setDelegate:nil queue:nil];
	}
	return got;
}
