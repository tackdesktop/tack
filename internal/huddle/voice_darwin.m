//go:build darwin && cgo

// The microphone and the speakers as one voice-processing unit: it knows what
// it plays and takes it out of what it hears, so that people on the other side
// don't hear themselves through this computer's speakers.

#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#include <stdint.h>
#include <stdlib.h>

extern void clackVoiceIn(uintptr_t h, int16_t *pcm, int n);
extern void clackVoiceOut(uintptr_t h, int16_t *pcm, int frames, int channels);
extern void clackVoiceMoved(uintptr_t h);

#define MOST_FRAMES 4096

typedef struct {
	AudioUnit unit;
	uintptr_t h;
	int channels;
	int16_t in[MOST_FRAMES];
	void *queue, *block; // the default devices' listener
} clack_voice;

static const AudioObjectPropertyAddress watched[2] = {
	{kAudioHardwarePropertyDefaultInputDevice, kAudioObjectPropertyScopeGlobal, 0},
	{kAudioHardwarePropertyDefaultOutputDevice, kAudioObjectPropertyScopeGlobal, 0},
};

static OSStatus heard(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *ts, UInt32 bus, UInt32 n, AudioBufferList *io) {
	clack_voice *v = ref;
	if (n > MOST_FRAMES) return noErr;
	AudioBufferList l = {1, {{1, n * 2, v->in}}};
	OSStatus e = AudioUnitRender(v->unit, flags, ts, 1, n, &l);
	if (e == noErr) clackVoiceIn(v->h, v->in, (int)n);
	return e;
}

static OSStatus plays(void *ref, AudioUnitRenderActionFlags *flags, const AudioTimeStamp *ts, UInt32 bus, UInt32 n, AudioBufferList *io) {
	clack_voice *v = ref;
	clackVoiceOut(v->h, io->mBuffers[0].mData, (int)n, v->channels);
	return noErr;
}

static AudioStreamBasicDescription pcm(int channels) {
	AudioStreamBasicDescription d = {48000, kAudioFormatLinearPCM, kAudioFormatFlagIsSignedInteger | kAudioFormatFlagIsPacked, 2 * channels, 1, 2 * channels, channels, 16, 0};
	return d;
}

static OSStatus choose(AudioUnit u, const char *uid, UInt32 bus) {
	if (!uid[0]) return noErr;
	CFStringRef s = CFStringCreateWithCString(NULL, uid, kCFStringEncodingUTF8);
	if (!s) return noErr;
	AudioObjectPropertyAddress a = {kAudioHardwarePropertyTranslateUIDToDevice, kAudioObjectPropertyScopeGlobal, 0};
	AudioDeviceID id = kAudioObjectUnknown;
	UInt32 size = sizeof id;
	OSStatus e = AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, sizeof s, &s, &size, &id);
	CFRelease(s);
	if (e != noErr || id == kAudioObjectUnknown) return noErr; // gone: the default one
	return AudioUnitSetProperty(u, kAudioOutputUnitProperty_CurrentDevice, kAudioUnitScope_Global, bus, &id, sizeof id);
}

void clack_voice_close(void *p) {
	clack_voice *v = p;
	if (v->block) {
		dispatch_queue_t q = (__bridge_transfer dispatch_queue_t)v->queue;
		AudioObjectPropertyListenerBlock b = (__bridge_transfer AudioObjectPropertyListenerBlock)v->block;
		for (int i = 0; i < 2; i++) AudioObjectRemovePropertyListenerBlock(kAudioObjectSystemObject, &watched[i], q, b);
		dispatch_sync(q, ^{}); // one already on its way
	}
	if (v->unit) {
		AudioOutputUnitStop(v->unit);
		AudioUnitUninitialize(v->unit);
		AudioComponentInstanceDispose(v->unit);
	}
	free(v);
}

void *clack_voice_open(uintptr_t h, const char *mic, const char *speakers, int *channels, int *step, int *err) {
	clack_voice *v = calloc(1, sizeof *v);
	v->h = h;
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
	if (!mic[0] || !speakers[0]) {
		dispatch_queue_t q = dispatch_queue_create("clack.voice", DISPATCH_QUEUE_SERIAL);
		AudioObjectPropertyListenerBlock b = ^(UInt32 n, const AudioObjectPropertyAddress *a) { clackVoiceMoved(h); };
		b = [b copy];
		for (int i = 0; i < 2; i++) AudioObjectAddPropertyListenerBlock(kAudioObjectSystemObject, &watched[i], q, b);
		v->queue = (__bridge_retained void *)q;
		v->block = (__bridge_retained void *)b;
	}
	return v;
}
