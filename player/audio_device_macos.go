// player/audio_device_macos.go — macOS Core Audio output device enumeration; the system chooses the output.

//go:build darwin && !ios

package player

/*
#cgo LDFLAGS: -framework CoreAudio -framework CoreFoundation
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static AudioDeviceID caDefaultOutput() {
	AudioObjectPropertyAddress addr = {
		kAudioHardwarePropertyDefaultOutputDevice,
		kAudioObjectPropertyScopeGlobal,
		kAudioObjectPropertyElementMain,
	};
	AudioDeviceID id = kAudioObjectUnknown;
	UInt32 sz = sizeof(id);
	AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &sz, &id);
	return id;
}

static int caOutputChannels(AudioDeviceID id) {
	AudioObjectPropertyAddress addr = {
		kAudioDevicePropertyStreamConfiguration,
		kAudioObjectPropertyScopeOutput,
		kAudioObjectPropertyElementMain,
	};
	UInt32 sz = 0;
	if (AudioObjectGetPropertyDataSize(id, &addr, 0, NULL, &sz) != noErr || sz == 0) return 0;
	AudioBufferList *bl = (AudioBufferList *)malloc(sz);
	if (AudioObjectGetPropertyData(id, &addr, 0, NULL, &sz, bl) != noErr) { free(bl); return 0; }
	int ch = 0;
	for (UInt32 i = 0; i < bl->mNumberBuffers; i++) ch += bl->mBuffers[i].mNumberChannels;
	free(bl);
	return ch;
}

static char* caStr(CFStringRef s) {
	if (s == NULL) return NULL;
	CFIndex len = CFStringGetMaximumSizeForEncoding(CFStringGetLength(s), kCFStringEncodingUTF8)+1;
	char *buf = (char*)malloc(len);
	CFStringGetCString(s, buf, len, kCFStringEncodingUTF8);
	CFRelease(s);
	return buf;
}

static char* caDevName(AudioDeviceID id) {
	AudioObjectPropertyAddress a = {kAudioObjectPropertyName, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
	CFStringRef s = NULL; UInt32 sz = sizeof(s);
	if (AudioObjectGetPropertyData(id, &a, 0, NULL, &sz, &s) != noErr) return NULL;
	return caStr(s);
}

static char* caDevUID(AudioDeviceID id) {
	AudioObjectPropertyAddress a = {kAudioDevicePropertyDeviceUID, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
	CFStringRef s = NULL; UInt32 sz = sizeof(s);
	if (AudioObjectGetPropertyData(id, &a, 0, NULL, &sz, &s) != noErr) return NULL;
	return caStr(s);
}

typedef struct { AudioDeviceID id; char *name; char *uid; } CADev;

static int caListOutputs(CADev **out, int *count) {
	AudioObjectPropertyAddress a = {kAudioHardwarePropertyDevices, kAudioObjectPropertyScopeGlobal, kAudioObjectPropertyElementMain};
	UInt32 sz = 0;
	if (AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &a, 0, NULL, &sz) != noErr) { *count=0; return -1; }
	int n = sz / sizeof(AudioDeviceID);
	AudioDeviceID *ids = (AudioDeviceID*)malloc(sz);
	if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &a, 0, NULL, &sz, ids) != noErr) { free(ids); *count=0; return -1; }
	int oc = 0;
	for (int i=0; i<n; i++) { if (caOutputChannels(ids[i])>0) oc++; }
	CADev *devs = (CADev*)calloc(oc, sizeof(CADev));
	int j = 0;
	for (int i=0; i<n && j<oc; i++) {
		if (caOutputChannels(ids[i])<=0) continue;
		devs[j].id = ids[i]; devs[j].name = caDevName(ids[i]); devs[j].uid = caDevUID(ids[i]); j++;
	}
	free(ids); *out = devs; *count = oc;
	return 0;
}

static void caFreeDevs(CADev *devs, int count) {
	for (int i=0; i<count; i++) { free(devs[i].name); free(devs[i].uid); }
	free(devs);
}
*/
import "C"
import (
	"fmt"
	"unsafe"
)

// ListAudioDevices enumerates Core Audio output devices.
func ListAudioDevices() ([]AudioDevice, error) {
	var cdevs *C.CADev
	var count C.int
	if C.caListOutputs(&cdevs, &count) != 0 {
		return nil, fmt.Errorf("Core Audio: failed to enumerate devices")
	}
	defer C.caFreeDevs(cdevs, count)

	defaultID := C.caDefaultOutput()
	slice := unsafe.Slice(cdevs, int(count))
	devices := make([]AudioDevice, int(count))
	for i, d := range slice {
		devices[i] = AudioDevice{
			Index:       int(d.id),
			Name:        C.GoString(d.uid),
			Description: C.GoString(d.name),
			Active:      d.id == defaultID,
		}
	}
	return devices, nil
}

// ddsonic (#330, F9): on macOS the system chooses this player's output.
// Upstream changed the system default output, which every application
// shares, to choose a device for the player: at start (restoring it only on
// a clean exit, over any change made meanwhile) and on each switch, while the
// open audio stream kept its original device. ddsonic never changes it. A
// per-player output needs a Core Audio queue device hook that the pinned
// audio backend does not expose; it is deferred with #215.

// SystemManagedOutput reports whether the system, not this player, chooses
// the output device. It is true on macOS.
func SystemManagedOutput() bool { return true }

// PrepareAudioDevice applies nothing on macOS: the player opens on the system
// output. Returns a no-op cleanup.
func PrepareAudioDevice(device string) func() { return func() {} }

// SwitchAudioDevice changes nothing on macOS and returns
// ErrAudioDeviceSystemManaged.
func SwitchAudioDevice(deviceName string) error {
	return ErrAudioDeviceSystemManaged
}
