//go:build darwin && !ios && cgo

package model

import (
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
)

// F9 (#330): on macOS the system chooses the output, so the device picker,
// IPC and the v2 device operation fail truthfully: no live success, no saved
// audio_device and the reported device unchanged.

const systemManagedText = "ddsonic uses the macOS system output"

func TestMacOSPickerSwitchFailsTruthfully(t *testing.T) {
	saver := &recordingConfigSaver{}
	m := newMacOSDeviceTestModel(saver)

	next, _ := m.Update(switchDeviceCmd("External Headphones")())

	got := next.(Model)
	if text := got.status.text; text != "Switch failed: "+systemManagedText {
		t.Fatalf("status = %q, want the system-managed failure", text)
	}
	assertMacOSUnsaved(t, got, saver)
}

func TestMacOSIPCSwitchFailsTruthfully(t *testing.T) {
	saver := &recordingConfigSaver{}
	m := newMacOSDeviceTestModel(saver)
	reply := make(chan ipc.Response, 1)

	next, _ := m.Update(ipc.DeviceMsg{Name: "External Headphones", Reply: reply})

	resp := <-reply
	if resp.OK || !strings.Contains(resp.Error, systemManagedText) {
		t.Fatalf("reply = %+v, want the system-managed failure", resp)
	}
	assertMacOSUnsaved(t, next.(Model), saver)
}

func TestMacOSV2SwitchFailsTruthfully(t *testing.T) {
	saver := &recordingConfigSaver{}
	m := newMacOSDeviceTestModel(saver)

	msg := m.handleV2Device(nil, "", ipc.Request{Name: "External Headphones"})().(ipcV2ResponseMsg)

	if msg.Response.OK || msg.Response.Error != systemManagedText {
		t.Fatalf("response = %+v, want the system-managed failure", msg.Response)
	}
	assertMacOSUnsaved(t, m, saver)
}

func newMacOSDeviceTestModel(saver ConfigSaver) Model {
	return New(&playbackFakeEngine{}, playlist.New(), nil, "", nil, nil, saver)
}

func assertMacOSUnsaved(t *testing.T, m Model, saver *recordingConfigSaver) {
	t.Helper()
	if v, ok := saver.values["audio_device"]; ok {
		t.Fatalf("saved audio_device = %q for a switch that did not happen", v)
	}
	if d := m.runtimeSnapshot().Device; d != "" {
		t.Fatalf("reported device = %q, want the system default (empty)", d)
	}
}
