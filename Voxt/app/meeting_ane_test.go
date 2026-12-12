package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sgl-project/sglang-omni/Voxt/internal/asr/ane"
	"github.com/sgl-project/sglang-omni/Voxt/internal/meeting"
)

// VOXTNEW_ANE_MODEL turns on the Neural Engine when voxtnew-ane is beside
// the helper.
func TestMeetingANEFromTheEnvironment(t *testing.T) {
	a, _, _ := newTestApp(t)
	dir := t.TempDir()
	a.host = &helperHost{bin: filepath.Join(dir, "voxtnew-helper")}
	t.Setenv(aneModelEnv, "")
	if e := a.newMeetingANE(); e != nil {
		t.Fatalf("unset: %+v, want none", e)
	}
	t.Setenv(aneModelEnv, "/models/cohere")
	if e := a.newMeetingANE(); e != nil {
		t.Fatalf("no voxtnew-ane: %+v, want none", e)
	}
	bin := filepath.Join(dir, ane.BinName)
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	e := a.newMeetingANE()
	if e == nil || e.Bin != bin || e.Dir != "/models/cohere" || e.Idle != aneIdle {
		t.Fatalf("engine %+v, want %s on /models/cohere", e, bin)
	}
}

// On the Neural Engine both tracks are recognised live and in the final
// pass by it: no speech model opens, and MTD does not take the system track
// even with speaker labels on.
func TestMeetingOnTheNeuralEngine(t *testing.T) {
	a, _, _ := newTestApp(t)
	a.prefs.General.MainLanguage = "zh-Hans"
	a.prefs.Features.Meeting.Speakers = true
	a.local = &meetingMTDLocal{provider: &meetingDiarizerFake{}}
	if !a.meetingMTDReady() {
		t.Fatal("MTD is not ready without the Neural Engine: the test proves nothing")
	}
	e := &ane.Engine{Bin: "voxtnew-ane", Dir: "models"}
	a.meetANE = e
	l := &meetingGateLocal{}
	a.local = l
	for _, src := range []meeting.Source{meeting.SourceMic, meeting.SourceSystem} {
		ta, err := a.meetingTrackASR(context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		if ta.Streamer != e || ta.File != e || !ta.Caps.Stream || ta.Pieces.Max <= 0 {
			t.Errorf("%s: %+v, want the engine live and final, in pieces", src, ta)
		}
		if ta.Lang != "zh-Hans" || ta.StreamReq.Lang != "zh-Hans" || ta.Script != "zh-Hans" {
			t.Errorf("%s: language %q/%q script %q, want zh-Hans", src, ta.Lang, ta.StreamReq.Lang, ta.Script)
		}
	}
	if l.opened != "" {
		t.Errorf("opened %s, want no speech model", l.opened)
	}
	a.local = &meetingMTDLocal{provider: &meetingDiarizerFake{}}
	if a.meetingMTDReady() {
		t.Error("MTD ready on the Neural Engine")
	}
	if d, err := a.meetingDiarizer(context.Background()); d != nil || err != nil {
		t.Errorf("diarizer %v, %v; want none", d, err)
	}
}
