//go:build darwin && cgo

#import <AVFoundation/AVFoundation.h>
#import <CoreMedia/CoreMedia.h>
#import <CoreVideo/CoreVideo.h>
#import <Foundation/Foundation.h>
#include <math.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#define CAM_FPS 15

extern void clackCamFrame(uintptr_t h, void *y, int ys, void *uv, int uvs, int w, int hh, int full, int hd);

// clack_is709 tells whether a picture's colours are BT.709's.
int clack_is709(CVImageBufferRef pb) {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
	CFTypeRef m = CVBufferGetAttachment(pb, kCVImageBufferYCbCrMatrixKey, NULL);
#pragma clang diagnostic pop
	return m != NULL && CFEqual(m, kCVImageBufferYCbCrMatrix_ITU_R_709_2);
}

// The capture queue's delegate: lock the NV12 buffer, let Go copy it,
// unlock. Go never blocks here (a full channel drops the frame).
@interface ClackCamDelegate : NSObject <AVCaptureVideoDataOutputSampleBufferDelegate>
@property(nonatomic) uintptr_t handle;
@property(nonatomic) double next; // the earliest the next picture is wanted
@end

@implementation ClackCamDelegate
- (void)captureOutput:(AVCaptureOutput *)output
    didOutputSampleBuffer:(CMSampleBufferRef)sb
           fromConnection:(AVCaptureConnection *)conn {
	double at = CMTimeGetSeconds(CMSampleBufferGetPresentationTimeStamp(sb));
	if (at < self.next - .005) { // a camera that gives more than was asked
		return;
	}
	self.next = fmax(self.next + 1.0 / CAM_FPS, at);
	CVImageBufferRef pb = CMSampleBufferGetImageBuffer(sb);
	if (pb == NULL || CVPixelBufferGetPlaneCount(pb) != 2) {
		return;
	}
	if (CVPixelBufferLockBaseAddress(pb, kCVPixelBufferLock_ReadOnly) != kCVReturnSuccess) {
		return;
	}
	OSType fmt = CVPixelBufferGetPixelFormatType(pb);
	clackCamFrame(self.handle,
	              CVPixelBufferGetBaseAddressOfPlane(pb, 0), (int)CVPixelBufferGetBytesPerRowOfPlane(pb, 0),
	              CVPixelBufferGetBaseAddressOfPlane(pb, 1), (int)CVPixelBufferGetBytesPerRowOfPlane(pb, 1),
	              (int)CVPixelBufferGetWidth(pb), (int)CVPixelBufferGetHeight(pb),
	              fmt == kCVPixelFormatType_420YpCbCr8BiPlanarFullRange, clack_is709(pb));
	CVPixelBufferUnlockBaseAddress(pb, kCVPixelBufferLock_ReadOnly);
}
@end

#define MOST_PIXELS (1280.0 * 720.0)

typedef struct {
	void *session;  // AVCaptureSession, retained
	void *output;   // AVCaptureVideoDataOutput, retained
	void *delegate; // ClackCamDelegate, retained
	void *queue;    // dispatch_queue_t, retained
} clackCam;

static char *dupErr(NSString *s) { return strdup(s.UTF8String ? s.UTF8String : "camera error"); }

// clack_cam_list is the cameras, the system's default first: a line for each
// one's uniqueID, one for its localizedName and one that says "built in" or
// nothing, malloc'd. It doesn't open
// them, so it never asks for access.
char *clack_cam_list(void) {
	@autoreleasepool {
		NSMutableArray<AVCaptureDevice *> *all = [NSMutableArray array];
		AVCaptureDevice *first = [AVCaptureDevice defaultDeviceWithMediaType:AVMediaTypeVideo];
		if (first != nil) {
			[all addObject:first];
		}
		NSMutableArray<AVCaptureDeviceType> *types = [NSMutableArray arrayWithObject:AVCaptureDeviceTypeBuiltInWideAngleCamera];
		if (@available(macOS 14.0, *)) {
			[types addObject:AVCaptureDeviceTypeExternal];
			[types addObject:AVCaptureDeviceTypeContinuityCamera];
		} else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
			[types addObject:AVCaptureDeviceTypeExternalUnknown];
#pragma clang diagnostic pop
		}
		AVCaptureDeviceDiscoverySession *found = [AVCaptureDeviceDiscoverySession discoverySessionWithDeviceTypes:types
		                                                                                                mediaType:AVMediaTypeVideo
		                                                                                                 position:AVCaptureDevicePositionUnspecified];
		for (AVCaptureDevice *dev in found.devices) {
			if (![dev.uniqueID isEqualToString:first.uniqueID]) {
				[all addObject:dev];
			}
		}
		NSMutableString *out = [NSMutableString string];
		for (AVCaptureDevice *dev in all) {
			NSString *name = [dev.localizedName stringByReplacingOccurrencesOfString:@"\n" withString:@" "];
			[out appendFormat:@"%@\n%@\n%@\n", dev.uniqueID, name, dev.transportType == 'bltn' ? @"built in" : @""];
		}
		return strdup(out.UTF8String ? out.UTF8String : "");
	}
}

// clack_cam_open starts camera uid, or the default one when it is "" or not
// connected, at about 960x540 (Chime's
// default camera size), 15 fps. It blocks while the session starts, so Go
// calls it off the main thread and the UI goroutine. NULL + *err on failure.
void *clack_cam_open(uintptr_t h, const char *uid, char **err) {
	@autoreleasepool {
		AVCaptureDevice *dev = *uid ? [AVCaptureDevice deviceWithUniqueID:@(uid)] : nil;
		if (dev == nil) {
			dev = [AVCaptureDevice defaultDeviceWithMediaType:AVMediaTypeVideo];
		}
		if (dev == nil) {
			*err = dupErr(@"no camera found");
			return NULL;
		}
		NSError *e = nil;
		AVCaptureDeviceInput *in = [AVCaptureDeviceInput deviceInputWithDevice:dev error:&e];
		if (in == nil) {
			*err = dupErr(e ? e.localizedDescription : @"can't open the camera");
			return NULL;
		}
		AVCaptureSession *s = [[AVCaptureSession alloc] init];
		[s beginConfiguration];
		NSArray *presets = @[ AVCaptureSessionPreset960x540, AVCaptureSessionPreset1280x720, AVCaptureSessionPreset640x480 ];
		for (NSString *p in presets) {
			if ([s canSetSessionPreset:p]) {
				s.sessionPreset = p;
				break;
			}
		}
		if (![s canAddInput:in]) {
			[s commitConfiguration];
			*err = dupErr(@"the camera is busy or unavailable");
			return NULL;
		}
		[s addInput:in];
		AVCaptureVideoDataOutput *o = [[AVCaptureVideoDataOutput alloc] init];
		o.videoSettings = @{(id)kCVPixelBufferPixelFormatTypeKey : @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange)};
		o.alwaysDiscardsLateVideoFrames = YES;
		ClackCamDelegate *d = [[ClackCamDelegate alloc] init];
		d.handle = h;
		dispatch_queue_t q = dispatch_queue_create("clack.huddle.camera", DISPATCH_QUEUE_SERIAL);
		[o setSampleBufferDelegate:d queue:q];
		if (![s canAddOutput:o]) {
			[s commitConfiguration];
			*err = dupErr(@"can't capture from this camera");
			return NULL;
		}
		[s addOutput:o];
		// 15 fps when the format allows it (else the camera's own rate)
		if ([dev lockForConfiguration:nil]) {
			for (AVFrameRateRange *r in dev.activeFormat.videoSupportedFrameRateRanges) {
				if (r.minFrameRate <= 15 && r.maxFrameRate >= 15) {
					dev.activeVideoMinFrameDuration = CMTimeMake(1, 15);
					dev.activeVideoMaxFrameDuration = CMTimeMake(1, 15);
					break;
				}
			}
			[dev unlockForConfiguration];
		}
		[s commitConfiguration];
		// A preset is a wish: some webcams give 1920x1080 at 30 a second all
		// the same. The size is made by the system, before it is copied.
		CMVideoDimensions dim = CMVideoFormatDescriptionGetDimensions(dev.activeFormat.formatDescription);
		if (dim.width > 0 && dim.height > 0 && (double)dim.width * dim.height > MOST_PIXELS) {
			double by = sqrt(MOST_PIXELS / ((double)dim.width * dim.height));
			NSMutableDictionary *at = [o.videoSettings mutableCopy];
			at[(id)kCVPixelBufferWidthKey] = @((int)(dim.width * by + .5) & ~1);
			at[(id)kCVPixelBufferHeightKey] = @((int)(dim.height * by) & ~1);
			o.videoSettings = at;
		}
		[s startRunning];
		if (!s.running) {
			[o setSampleBufferDelegate:nil queue:NULL];
			*err = dupErr(@"the camera didn't start (in use by another app?)");
			return NULL;
		}
		clackCam *c = calloc(1, sizeof *c);
		c->session = (__bridge_retained void *)s;
		c->output = (__bridge_retained void *)o;
		c->delegate = (__bridge_retained void *)d;
		c->queue = (__bridge_retained void *)q;
		return c;
	}
}

// clack_cam_close stops capture and returns once no frame callback can
// still be running (so Go may free the handle).
void clack_cam_close(void *p) {
	clackCam *c = p;
	@autoreleasepool {
		AVCaptureSession *s = (__bridge_transfer AVCaptureSession *)c->session;
		AVCaptureVideoDataOutput *o = (__bridge_transfer AVCaptureVideoDataOutput *)c->output;
		ClackCamDelegate *d = (__bridge_transfer ClackCamDelegate *)c->delegate;
		dispatch_queue_t q = (__bridge_transfer dispatch_queue_t)c->queue;
		[s stopRunning];
		[o setSampleBufferDelegate:nil queue:NULL];
		dispatch_sync(q, ^{}); // drain a callback already in flight
		(void)d;
	}
	free(c);
}
