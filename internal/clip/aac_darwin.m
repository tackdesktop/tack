//go:build darwin && cgo

#include <AudioToolbox/AudioToolbox.h>
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	AudioConverterRef c;
	const int16_t *in;
	UInt32 left; // samples
	int ended;
} clackAAC;

enum { needMore = 1 };

static OSStatus feed(AudioConverterRef c, UInt32 *n, AudioBufferList *io, AudioStreamPacketDescription **d, void *u) {
	clackAAC *e = u;
	if (e->left == 0) {
		*n = 0;
		io->mBuffers[0].mDataByteSize = 0;
		return e->ended ? noErr : needMore;
	}
	UInt32 k = *n < e->left ? *n : e->left;
	io->mBuffers[0].mData = (void *)e->in;
	io->mBuffers[0].mDataByteSize = k * 2;
	io->mBuffers[0].mNumberChannels = 1;
	e->in += k;
	e->left -= k;
	*n = k;
	return noErr;
}

// clack_aac_new makes an AAC-LC encoder of mono sound; prime gets how many samples of
// silence it begins with.
void *clack_aac_new(int rate, int bps, int *prime, int *status) {
	AudioStreamBasicDescription in = {0}, out = {0};
	in.mSampleRate = rate;
	in.mFormatID = kAudioFormatLinearPCM;
	in.mFormatFlags = kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked;
	in.mBytesPerPacket = in.mBytesPerFrame = 2;
	in.mFramesPerPacket = 1;
	in.mChannelsPerFrame = 1;
	in.mBitsPerChannel = 16;
	out.mSampleRate = rate;
	out.mFormatID = kAudioFormatMPEG4AAC;
	out.mFramesPerPacket = 1024;
	out.mChannelsPerFrame = 1;
	clackAAC *e = calloc(1, sizeof *e);
	OSStatus st = AudioConverterNew(&in, &out, &e->c);
	if (st != noErr) {
		*status = (int)st;
		free(e);
		return NULL;
	}
	UInt32 rateBps = (UInt32)bps;
	AudioConverterSetProperty(e->c, kAudioConverterEncodeBitRate, sizeof rateBps, &rateBps);
	AudioConverterPrimeInfo p = {0};
	UInt32 sz = sizeof p;
	*prime = 2112;
	if (AudioConverterGetProperty(e->c, kAudioConverterPrimeInfo, &sz, &p) == noErr && p.leadingFrames > 0) {
		*prime = (int)p.leadingFrames;
	}
	*status = 0;
	return e;
}

// clack_aac_next writes the next packet into out and returns its size: 0 when it needs
// more sound (or, at the end, when there is no more), negative for an error. in is what
// was not taken before, and left gets how much of it still is not.
int clack_aac_next(void *v, const int16_t *in, int n, int end, uint8_t *out, int cap, int *left) {
	clackAAC *e = v;
	e->in = in;
	e->left = (UInt32)n;
	e->ended = end;
	AudioBufferList l;
	l.mNumberBuffers = 1;
	l.mBuffers[0].mNumberChannels = 1;
	l.mBuffers[0].mDataByteSize = (UInt32)cap;
	l.mBuffers[0].mData = out;
	UInt32 packets = 1;
	AudioStreamPacketDescription d = {0};
	OSStatus st = AudioConverterFillComplexBuffer(e->c, feed, e, &packets, &l, &d);
	*left = (int)e->left;
	e->in = NULL;
	if (st != noErr && st != needMore) {
		return st < 0 ? (int)st : -(int)st;
	}
	return packets == 0 ? 0 : (int)d.mDataByteSize;
}

void clack_aac_free(void *v) {
	clackAAC *e = v;
	AudioConverterDispose(e->c);
	free(e);
}
