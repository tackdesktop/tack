//go:build darwin && cgo

package huddle

/*
#cgo LDFLAGS: -framework Accelerate
#include <Accelerate/Accelerate.h>

// info[full]: what one BT.601 picture's numbers mean, worked out once.
static vImage_YpCbCrToARGB clack_yuv[2];

static int clack_yuv_ready(void) {
	vImage_YpCbCrPixelRange video = {16, 128, 235, 240, 255, 0, 255, 0}, full = {0, 128, 255, 255, 255, 0, 255, 0};
	return vImageConvert_YpCbCrToARGB_GenerateConversion(kvImage_YpCbCrToARGBMatrix_ITU_R_601_4, &video, &clack_yuv[0], kvImage420Yp8_Cb8_Cr8, kvImageARGB8888, kvImageNoFlags) == kvImageNoError &&
		vImageConvert_YpCbCrToARGB_GenerateConversion(kvImage_YpCbCrToARGBMatrix_ITU_R_601_4, &full, &clack_yuv[1], kvImage420Yp8_Cb8_Cr8, kvImageARGB8888, kvImageNoFlags) == kvImageNoError;
}

static int clack_yuv_rgba(void *dst, int stride, int w, int h, void *y, void *cb, void *cr, int ys, int cs, int full) {
	const uint8_t rgba[4] = {1, 2, 3, 0};
	vImage_Buffer d = {dst, h, w, stride}, p = {y, h, w, ys}, b = {cb, h / 2, w / 2, cs}, r = {cr, h / 2, w / 2, cs};
	return vImageConvert_420Yp8_Cb8_Cr8ToARGB8888(&p, &b, &r, &d, &clack_yuv[full], rgba, 255, kvImageDoNotTile) == kvImageNoError;
}
*/
import "C"

import (
	"image"
	"unsafe"
)

func init() {
	if C.clack_yuv_ready() != 0 {
		systemYUV = vImageYUV
	}
}

// vImageYUV is yuv420ToRGBA by the system, which does many pixels at a time.
// It takes pictures of even sizes; the caller checked the planes.
func vImageYUV(dst *image.RGBA, Y, Cb, Cr []byte, ys, cs, cropX, cropY int, full bool) bool {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	if (w|h|cropX|cropY)&1 != 0 || w == 0 || h == 0 {
		return false
	}
	c, f := cropY/2*cs+cropX/2, C.int(0)
	if full {
		f = 1
	}
	_ = Y[(cropY+h-1)*ys+cropX+w-1]
	_, _ = Cb[c+(h/2-1)*cs+w/2-1], Cr[c+(h/2-1)*cs+w/2-1]
	_ = dst.Pix[(h-1)*dst.Stride+4*w-1]
	return C.clack_yuv_rgba(unsafe.Pointer(&dst.Pix[0]), C.int(dst.Stride), C.int(w), C.int(h), unsafe.Pointer(&Y[cropY*ys+cropX]),
		unsafe.Pointer(&Cb[c]), unsafe.Pointer(&Cr[c]), C.int(ys), C.int(cs), f) != 0
}
