//go:build darwin && cgo

// The microphone and the speakers as one voice-processing unit: it knows what
// it plays and takes it out of what it hears, so that people on the other side
// don't hear themselves through this computer's speakers.

#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <mach/mach.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

extern void clackVoiceMoved(uintptr_t h);

#define MOST_FRAMES 4096

// What the microphone heard, on its way from the sound card's thread to ours.
// That thread has a few milliseconds each time and mustn't wait for Go, which
// on a busy computer can take many times that: what it can't take is lost, a
// hole in a word.
#define RING 65536 // samples, over a second
#define FADE 240   // samples a channel, 5 ms

typedef struct {
	int16_t pcm[RING];
	_Atomic uint32_t in, out; // ever written, ever read
	_Atomic int over;
	_Atomic uint32_t step, dry; // of the speakers' side: the last taken at once, how often it had too little
	semaphore_t more;
} clack_ring;

void *clack_ring_new(void) {
	clack_ring *r = calloc(1, sizeof *r);
	if (r && semaphore_create(mach_task_self(), &r->more, SYNC_POLICY_FIFO, 0) != KERN_SUCCESS) {
		free(r);
		r = NULL;
	}
	return r;
}

void clack_ring_free(void *p) {
	clack_ring *r = p;
	semaphore_destroy(mach_task_self(), r->more);
	free(r);
}

// one writer; what doesn't fit is dropped
void clack_ring_write(void *p, const int16_t *pcm, int n) {
	clack_ring *r = p;
	uint32_t in = atomic_load_explicit(&r->in, memory_order_relaxed), out = atomic_load_explicit(&r->out, memory_order_acquire);
	if (n > 0 && (uint32_t)n <= RING - (in - out)) {
		uint32_t at = in % RING, first = (uint32_t)n < RING - at ? (uint32_t)n : RING - at;
		memcpy(r->pcm + at, pcm, first * 2);
		memcpy(r->pcm, pcm + first, ((uint32_t)n - first) * 2);
		atomic_store_explicit(&r->in, in + (uint32_t)n, memory_order_release);
	}
	semaphore_signal(r->more);
}

// one reader: waits for samples and takes up to most of them; -1 when it is over
int clack_ring_read(void *p, int16_t *pcm, int most) {
	clack_ring *r = p;
	for (;;) {
		if (atomic_load(&r->over)) return -1;
		uint32_t out = atomic_load_explicit(&r->out, memory_order_relaxed), in = atomic_load_explicit(&r->in, memory_order_acquire);
		uint32_t n = in - out < (uint32_t)most ? in - out : (uint32_t)most;
		if (n > 0) {
			uint32_t at = out % RING, first = n < RING - at ? n : RING - at;
			memcpy(pcm, r->pcm + at, first * 2);
			memcpy(pcm + first, r->pcm, (n - first) * 2);
			atomic_store_explicit(&r->out, out + n, memory_order_release);
			return (int)n;
		}
		semaphore_wait(r->more);
	}
}

// The other way, what the speakers play: the sound card's thread takes what
// there is and says so, never waiting; ours keeps some ahead.
int clack_ring_take(void *p, int16_t *pcm, int n) {
	clack_ring *r = p;
	uint32_t out = atomic_load_explicit(&r->out, memory_order_relaxed), in = atomic_load_explicit(&r->in, memory_order_acquire);
	uint32_t got = in - out < (uint32_t)n ? in - out : (uint32_t)n, at = out % RING, first = got < RING - at ? got : RING - at;
	memcpy(pcm, r->pcm + at, first * 2);
	memcpy(pcm + first, r->pcm, (got - first) * 2);
	atomic_store_explicit(&r->out, out + got, memory_order_release);
	atomic_store_explicit(&r->step, (uint32_t)n, memory_order_relaxed);
	if (got < (uint32_t)n) atomic_fetch_add_explicit(&r->dry, 1, memory_order_relaxed);
	semaphore_signal(r->more);
	return (int)got;
}

// waits until some was taken, then how many samples to put in to have most
// ahead, or two of the card's steps when those are longer; -1 when it is over
int clack_ring_room(void *p, int most) {
	clack_ring *r = p;
	for (;;) {
		if (atomic_load(&r->over)) return -1;
		uint32_t step = atomic_load_explicit(&r->step, memory_order_relaxed), want = (uint32_t)most > 2 * step ? (uint32_t)most : 2 * step;
		if (want > RING / 2) want = RING / 2;
		uint32_t have = atomic_load_explicit(&r->in, memory_order_relaxed) - atomic_load_explicit(&r->out, memory_order_acquire);
		if (have < want) return (int)(want - have);
		semaphore_wait(r->more);
	}
}

int clack_ring_dry(void *p) { return (int)atomic_exchange(&((clack_ring *)p)->dry, 0); }

void clack_ring_end(void *p) {
	clack_ring *r = p;
	atomic_store(&r->over, 1);
	semaphore_signal(r->more);
}

typedef struct {
	AudioUnit unit;
	uintptr_t h;
	void *ring, *out;
	int channels;
	int16_t last[2]; // what the speakers played last
	int faint;       // samples a channel until it is back at full
	int16_t in[MOST_FRAMES];
	void *watch;
} clack_voice;

static const AudioObjectPropertyAddress watched[3] = {
	{kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal, 0},
	{kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, 0},
	{kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, 0},
};

static OSStatus heard(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *ts, UInt32 bus, UInt32 n, AudioBufferList *io) {
	clack_voice *v = ref;
	if (n > MOST_FRAMES) return noErr;
	AudioBufferList l = {1, {{1, n * 2, v->in}}};
	OSStatus e = AudioUnitRender(v->unit, flags, ts, 1, n, &l);
	if (e == noErr) clack_ring_write(v->ring, v->in, (int)n);
	return e;
}

static OSStatus plays(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *ts, UInt32 bus, UInt32 n, AudioBufferList *io) {
	clack_voice *v = ref;
	int16_t *pcm = io->mBuffers[0].mData;
	int ch = v->channels, all = (int)n * ch, got = clack_ring_take(v->out, pcm, all);
	for (int i = 0; i < got && v->faint > 0; i++) { // back after a hole
		pcm[i] = (int16_t)(pcm[i] * (FADE - v->faint) / FADE);
		if (i % ch == ch - 1) v->faint--;
	}
	if (got > 0) for (int c = 0; c < ch; c++) v->last[c] = pcm[got - ch + c];
	for (int i = got; i < all; i++) { // too little: down to nothing, not off with a click
		v->last[i % ch] = (int16_t)(v->last[i % ch] * 31 / 32);
		pcm[i] = v->last[i % ch];
		v->faint = FADE;
	}
	return noErr;
}

static AudioStreamBasicDescription pcm(int channels) {
	AudioStreamBasicDescription d = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * channels, 1, 2 * channels, channels, 16, 0};
	return d;
}

// named is the device with that name, or none.
static AudioDeviceID named(const char *uid) {
	AudioDeviceID id = kAudioObjectUnknown;
	if (!uid[0]) return id;
	CFStringRef s = CFStringCreateWithCString(NULL, uid, kCFStringEncodingUTF8);
	if (!s) return id;
	AudioObjectPropertyAddress a = {kAudioHardwarePropertyTranslateUIDToDevice, kAudioObjectPropertyScopeGlobal, 0};
	UInt32 size = sizeof id;
	if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, sizeof s, &s, &size, &id) != noErr) id = kAudioObjectUnknown;
	CFRelease(s);
	return id;
}

static OSStatus choose(AudioUnit u, const char *uid, UInt32 bus) {
	AudioDeviceID id = named(uid);
	if (id == kAudioObjectUnknown) return noErr; // the default one, also when it is gone
	return AudioUnitSetProperty(u, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, bus, &id, sizeof id);
}

// opens is the device that is opened for uid now: that one, or while it is gone
// (or none was picked) the system's default.
static AudioDeviceID opens(const char *uid, AudioObjectPropertySelector def) {
	AudioDeviceID id = named(uid);
	UInt32 size = sizeof id;
	AudioObjectPropertyAddress a = {def, kAudioObjectPropertyScopeGlobal, 0};
	if (id == kAudioObjectUnknown && AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, 0, NULL, &size, &id) != noErr) id = kAudioObjectUnknown;
	return id;
}

typedef struct {
	void *queue, *block;
} clack_watch;

// clack_watch_new calls clackVoiceMoved(h) when other devices would be opened
// for mic and speakers than now.
void *clack_watch_new(uintptr_t h, const char *mic, const char *speakers) {
	NSString *m = @(mic), *s = @(speakers);
	AudioDeviceID in = opens(mic, kAudioHardwarePropertyDefaultInputDevice), out = opens(speakers, kAudioHardwarePropertyDefaultOutputDevice);
	dispatch_queue_t q = dispatch_queue_create("clack.voice", DISPATCH_QUEUE_SERIAL);
	AudioObjectPropertyListenerBlock b = ^(UInt32 n, const AudioObjectPropertyAddress *a) {
		if (opens(m.UTF8String, kAudioHardwarePropertyDefaultInputDevice) != in || opens(s.UTF8String, kAudioHardwarePropertyDefaultOutputDevice) != out) clackVoiceMoved(h);
	};
	b = [b copy];
	for (int i = 0; i < 3; i++) AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &watched[i], q, b);
	clack_watch *w = calloc(1, sizeof *w);
	w->queue = (__bridge_retained void *)q;
	w->block = (__bridge_retained void *)b;
	return w;
}

void clack_watch_free(void *p) {
	clack_watch *w = p;
	if (!w) return;
	dispatch_queue_t q = (__bridge_transfer dispatch_queue_t)w->queue;
	AudioObjectPropertyListenerBlock b = (__bridge_transfer AudioObjectPropertyListenerBlock)w->block;
	for (int i = 0; i < 3; i++) AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &watched[i], q, b);
	dispatch_sync(q, ^{}); // one already on its way
	free(w);
}

void clack_voice_close(void *p) {
	clack_voice *v = p;
	clack_watch_free(v->watch);
	if (v->unit) {
		AudioOutputUnitStop(v->unit);
		AudioUnitUninitialize(v->unit);
		AudioComponentInstanceDispose(v->unit);
	}
	free(v);
}

void *clack_voice_open(uintptr_t h, void *ring, void *speak, const char *mic, const char *speakers, int *channels, int *step, int *err) {
	clack_voice *v = calloc(1, sizeof *v);
	v->h = h;
	v->watch = clack_watch_new(h, mic, speakers); // before they are opened: one may go meanwhile
	v->ring = ring;
	v->out = speak;
	AudioComponentDescription d = {kAudioUnitType_Output, kAudioUnitSubType_VoiceProcessingIO, kAudioUnitManufacturer_Apple, 0, 0};
	AudioComponent c = AudioComponentFindNext(NULL, &d);
	OSStatus e = c ? noErr : -1;
	UInt32 on = 1, off = 0, most = MOST_FRAMES;
#define TRY(n, call) if (e == noErr) { *step = n; e = (call); }
	TRY(1, AudioComponentInstanceNew(c, &v->unit));
	TRY(2, AudioUnitSetProperty(v->unit, kAudioOutputUnitProperty_EnableIO, kAudioUnitScope_Input, 1, &on, sizeof on));
	TRY(3, choose(v->unit, mic, 1));
	TRY(4, choose(v->unit, speakers, 0));
	AudioStreamBasicDescription f = pcm(1);
	TRY(5, AudioUnitSetProperty(v->unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Output, 1, &f, sizeof f));
	v->channels = 2;
	f = pcm(2);
	if (e == noErr && AudioUnitSetProperty(v->unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, 0, &f, sizeof f) != noErr) {
		v->channels = 1;
		f = pcm(1);
		TRY(6, AudioUnitSetProperty(v->unit, kAudioUnitProperty_StreamFormat, kAudioUnitScope_Input, 0, &f, sizeof f));
	}
	TRY(7, AudioUnitSetProperty(v->unit, kAudioUnitProperty_MaximumFramesPerSlice, kAudioUnitScope_Global, 0, &most, sizeof most));
	AURenderCallbackStruct in = {heard, v}, out = {plays, v};
	TRY(8, AudioUnitSetProperty(v->unit, kAudioOutputUnitProperty_SetInputCallback, kAudioUnitScope_Global, 1, &in, sizeof in));
	TRY(9, AudioUnitSetProperty(v->unit, kAudioUnitProperty_SetRenderCallback, kAudioUnitScope_Input, 0, &out, sizeof out));
	if (e == noErr) {
		// the huddle has its own gain, a preference (apm.go)
		AudioUnitSetProperty(v->unit, kAUVoiceIOProperty_VoiceProcessingEnableAGC, kAudioUnitScope_Global, 1, &off, sizeof off);
		if (getenv("CLACK_ECHO_BYPASS")) { // the test's: the same unit, doing nothing
			AudioUnitSetProperty(v->unit, kAUVoiceIOProperty_BypassVoiceProcessing, kAudioUnitScope_Global, 0, &on, sizeof on);
		}
		if (@available(macOS 14.0, *)) { // music and videos stay as loud as they can
			AUVoiceIOOtherAudioDuckingConfiguration duck = {false, kAUVoiceIOOtherAudioDuckingLevelMin};
			AudioUnitSetProperty(v->unit, kAUVoiceIOProperty_OtherAudioDuckingConfiguration, kAudioUnitScope_Global, 0, &duck, sizeof duck);
		}
	}
	TRY(10, AudioUnitInitialize(v->unit));
	TRY(11, AudioOutputUnitStart(v->unit));
#undef TRY
	if (e != noErr) {
		*err = (int)e;
		clack_voice_close(v);
		return NULL;
	}
	*channels = v->channels;
	return v;
}
