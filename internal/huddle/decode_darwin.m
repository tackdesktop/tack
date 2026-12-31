//go:build darwin && cgo

#import <Accelerate/Accelerate.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <Foundation/Foundation.h>
#import <VideoToolbox/VideoToolbox.h>
#include <stdlib.h>

// clack_dec decodes with VideoToolbox, one access unit at a time.
typedef struct {
	CMVideoFormatDescriptionRef format;
	VTDecompressionSessionRef session;
	CVPixelBufferRef picture; // the last one
	OSStatus status;
	int hd;
} clack_dec;

static void got(void *ref, void *frame, OSStatus status, VTDecodeInfoFlags info, CVImageBufferRef picture, CMTime at, CMTime dur) {
	clack_dec *d = ref;
	d->status = status;
	if (status == noErr && picture && !(info & kVTDecodeInfo_FrameDropped)) d->picture = CVPixelBufferRetain(picture);
}

static void forget(clack_dec *d) {
	if (d->picture) CVPixelBufferRelease(d->picture);
	d->picture = NULL;
}

static void stop(clack_dec *d) {
	forget(d);
	if (d->session) {
		VTDecompressionSessionInvalidate(d->session);
		CFRelease(d->session);
	}
	d->session = NULL;
}

void *clack_dec_new(void) { return calloc(1, sizeof(clack_dec)); }

void clack_dec_free(void *p) {
	clack_dec *d = p;
	stop(d);
	if (d->format) CFRelease(d->format);
	free(d);
}

// clack_dec_format takes the parameter sets of what comes from now on: n of
// them, one after the other in all.
int clack_dec_format(void *p, int n, const uint8_t *all, const size_t *sizes) {
	clack_dec *d = p;
	const uint8_t *sets[n];
	for (int i = 0; i < n; all += sizes[i++]) sets[i] = all;
	CMVideoFormatDescriptionRef f = NULL;
	OSStatus e = CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, n, sets, sizes, 4, &f);
	if (e != noErr) return e;
	if (d->format) CFRelease(d->format);
	d->format = f;
	CFStringRef m = CMFormatDescriptionGetExtension(f, kCMFormatDescriptionExtension_YCbCrMatrix);
	d->hd = m && CFEqual(m, kCMFormatDescriptionYCbCrMatrix_ITU_R_709_2);
	if (d->session && !VTDecompressionSessionCanAcceptFormatDescription(d->session, f)) stop(d);
	return noErr;
}

// clack_dec_decode takes the slices of a picture, each behind its size. *made is
// whether there is a new picture.
int clack_dec_decode(void *p, void *slices, size_t n, int *made) {
	clack_dec *d = p;
	forget(d);
	*made = 0;
	if (!d->session) @autoreleasepool {
		NSDictionary *as = @{
			(id)kCVPixelBufferPixelFormatTypeKey : @[ @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange), @(kCVPixelFormatType_420YpCbCr8BiPlanarFullRange) ],
			(id)kCVPixelBufferIOSurfacePropertiesKey : @{},
		};
		VTDecompressionOutputCallbackRecord cb = {got, d};
		OSStatus e = VTDecompressionSessionCreate(NULL, d->format, NULL, (__bridge CFDictionaryRef)as, &cb, &d->session);
		if (e != noErr) {
			d->session = NULL;
			return e;
		}
		VTSessionSetProperty(d->session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
	}
	CMBlockBufferRef block = NULL;
	CMSampleBufferRef sample = NULL;
	OSStatus e = CMBlockBufferCreateWithMemoryBlock(NULL, slices, n, kCFAllocatorNull, NULL, 0, n, 0, &block);
	if (e == noErr) e = CMSampleBufferCreateReady(NULL, block, d->format, 1, 0, NULL, 1, &n, &sample);
	d->status = noErr;
	if (e == noErr) e = VTDecompressionSessionDecodeFrame(d->session, sample, 0, NULL, NULL); // back once got was called
	if (e == noErr) e = d->status;
	if (sample) CFRelease(sample);
	if (block) CFRelease(block);
	if (e == kVTInvalidSessionErr || e == kVTVideoDecoderMalfunctionErr) stop(d); // the next whole one gets another
	*made = d->picture != NULL;
	return e;
}

void clack_dec_size(void *p, int *w, int *h) {
	clack_dec *d = p;
	*w = *h = 0;
	if (!d->picture || CVPixelBufferGetPlaneCount(d->picture) != 2) return;
	*w = (int)CVPixelBufferGetWidth(d->picture);
	*h = (int)CVPixelBufferGetHeight(d->picture);
}

// [full + 2*hd], as clack_yuv
static vImage_YpCbCrToARGB colours[4];

int clack_dec_ready(void) {
	vImage_YpCbCrPixelRange video = {16, 128, 235, 240, 255, 0, 255, 0}, full = {0, 128, 255, 255, 255, 0, 255, 0};
	for (int i = 0; i < 4; i++) {
		if (vImageConvert_YpCbCrToARGB_GenerateConversion(i & 2 ? kvImage_YpCbCrToARGBMatrix_ITU_R_709_2 : kvImage_YpCbCrToARGBMatrix_ITU_R_601_4,
		                                                  i & 1 ? &full : &video, &colours[i], kvImage420Yp8_CbCr8, kvImageARGB8888, kvImageNoFlags) != kvImageNoError) {
			return 0;
		}
	}
	return 1;
}

int clack_dec_draw(void *p, void *dst, int stride, int w, int h) {
	clack_dec *d = p;
	CVPixelBufferRef b = d->picture;
	if (!b || CVPixelBufferLockBaseAddress(b, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) return 0;
	const uint8_t rgba[4] = {1, 2, 3, 0};
	vImage_Buffer to = {dst, h, w, stride}, y = {CVPixelBufferGetBaseAddressOfPlane(b, 0), h, w, CVPixelBufferGetBytesPerRowOfPlane(b, 0)},
	              c = {CVPixelBufferGetBaseAddressOfPlane(b, 1), h / 2, w / 2, CVPixelBufferGetBytesPerRowOfPlane(b, 1)};
	int is = (CVPixelBufferGetPixelFormatType(b) == kCVPixelFormatType_420YpCbCr8BiPlanarFullRange) + 2 * d->hd;
	int ok = vImageConvert_420Yp8_CbCr8ToARGB8888(&y, &c, &to, &colours[is], rgba, 255, kvImageDoNotTile) == kvImageNoError;
	CVPixelBufferUnlockBaseAddress(b, kCVPixelBufferLock_ReadOnly);
	return ok;
}
