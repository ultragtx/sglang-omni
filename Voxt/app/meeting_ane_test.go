package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sgl-project/sglang-omni/Voxt/internal/asr/ane"
	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
	"github.com/sgl-project/sglang-omni/Voxt/internal/meeting"
	"github.com/sgl-project/sglang-omni/Voxt/internal/models"
	"github.com/sgl-project/sglang-omni/Voxt/internal/settings"
	"github.com/sgl-project/sglang-omni/Voxt/internal/store"
)

// aneHelper gives a voxtnew-ane beside a's helper.
func aneHelper(t *testing.T, a *app) string {
	t.Helper()
	dir := t.TempDir()
	host := a.host
	a.host = &helperHost{bin: filepath.Join(dir, "voxtnew-helper")}
	defer func() { a.host = host }() // the settings' changes talk to the helper
	bin := filepath.Join(dir, ane.BinName)
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	a.findMeetingANE()
	return bin
}

// The switch uses the chosen model once it is installed, Nano unless 2B is
// chosen; VOXTNEW_ANE_MODEL a folder of compiled models; neither without
// voxtnew-ane beside the helper.
func TestMeetingANESetup(t *testing.T) {
	a, _, _ := newTestApp(t)
	t.Setenv(aneModelEnv, "")
	a.models, _ = openTestModels(t)
	a.prefs.Features.Meeting.PowerSaving = true
	host := a.host
	a.host = &helperHost{bin: filepath.Join(t.TempDir(), "voxtnew-helper")}
	a.findMeetingANE()
	a.host = host
	if e := a.meetingANE(); e != nil {
		t.Fatalf("no voxtnew-ane: %+v, want none", e)
	}
	bin := aneHelper(t, a)
	if e := a.meetingANE(); e != nil || a.meetingANEOn() {
		t.Fatalf("not downloaded: %+v, want none", e)
	}
	a.models, _ = openTestModels(t, models.ANECohereNano)
	e := a.meetingANE()
	if e == nil || e.Bin != bin || e.Dir != a.models.Dir(models.ANECohereNano) || e.Idle != aneIdle {
		t.Fatalf("engine %+v, want %s on Nano", e, bin)
	}
	if again := a.meetingANE(); again != e || !a.meetingANEOn() {
		t.Fatal("a second meeting got another engine")
	}
	a.setMeetingANEModel(models.ANECohere2B)
	if e := a.meetingANE(); e != nil || aneModelIndex(a.prefs.Features.Meeting) != 1 {
		t.Fatalf("2B chosen, not downloaded: %+v, want none", e)
	}
	a.setMeetingANEModel("")
	a.setMeetingPowerSaving(false)
	if e := a.meetingANE(); e != nil || a.meetingANEOn() {
		t.Fatalf("switched off: %+v, want none", e)
	}
	t.Setenv(aneModelEnv, "/models/cohere")
	if e := a.meetingANE(); e == nil || e.Dir != "/models/cohere" {
		t.Fatalf("environment: %+v, want /models/cohere", e)
	}
}

// On the Neural Engine both tracks are recognised live and in the final
// pass by it: no speech model opens, and MTD does not take the system track
// even with speaker labels on. Transcribe again with Qwen opens the speech
// model.
func TestMeetingOnTheNeuralEngine(t *testing.T) {
	a, _, _ := newTestApp(t)
	a.prefs.General.MainLanguage = "zh-Hans"
	a.prefs.Features.Meeting.Speakers = true
	a.local = &meetingMTDLocal{provider: &meetingDiarizerFake{}}
	if !a.meetingMTDReady() {
		t.Fatal("MTD is not ready without the Neural Engine: the test proves nothing")
	}
	aneHelper(t, a)
	t.Setenv(aneModelEnv, "models")
	e := a.meetingANE()
	l := &meetingGateLocal{}
	a.local = l
	for _, src := range []meeting.Source{meeting.SourceMic, meeting.SourceSystem} {
		ta, err := a.meetingTrackASR(context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		if ta.Streamer != e || ta.File != e || !ta.Caps.Stream || ta.Pieces.Max <= 0 || !ta.SentencePieces || !ta.OwnVAD || ta.VADModel != nil {
			t.Errorf("%s: %+v, want the engine live and final, in pieces", src, ta)
		}
		if ta.Lang != "zh-Hans" || ta.StreamReq.Lang != "zh-Hans" || ta.Script != "zh-Hans" {
			t.Errorf("%s: language %q/%q script %q, want zh-Hans", src, ta.Lang, ta.StreamReq.Lang, ta.Script)
		}
	}
	if l.opened != "" {
		t.Errorf("opened %s, want no speech model", l.opened)
	}
	ta, err := a.meetingTrackASR(context.WithValue(context.Background(), qwenPass{}, true), meeting.SourceSystem)
	if err != nil || ta.Streamer == e || l.opened == "" {
		t.Errorf("with Qwen: %+v, %v, opened %q; want the speech model", ta, err, l.opened)
	}
	a.local = &meetingMTDLocal{provider: &meetingDiarizerFake{}}
	if a.meetingMTDReady() {
		t.Error("MTD ready on the Neural Engine")
	}
	if d, err := a.meetingDiarizer(context.Background()); d != nil || err != nil {
		t.Errorf("diarizer %v, %v; want none", d, err)
	}
}

// Power-saving meetings' row: nothing under the switch while it is off;
// on, both models with Download, its progress and Cancel, or Delete, and
// how the chosen one loads.
func TestPowerSavingRow(t *testing.T) {
	tr := i18n.NewTranslator("en")
	row := func(change func(*settingsExperimentalStateInput)) powerSavingViewState {
		c := settingsExperimentalStateInput{ANEBin: true, ANEStatus: map[string]models.Status{}}
		c.Features.Meeting = settings.Meeting{PowerSaving: true}
		change(&c)
		return buildPowerSavingViewState(tr, c)
	}
	if r := row(func(c *settingsExperimentalStateInput) { c.Features.Meeting.PowerSaving = false }); r.On || len(r.Models) > 0 {
		t.Errorf("off: %+v", r)
	}
	if r := row(func(c *settingsExperimentalStateInput) { c.ANEBin = false }); r.Warning == "" || len(r.Models) > 0 {
		t.Errorf("no voxtnew-ane: %+v", r)
	}
	r := row(func(*settingsExperimentalStateInput) {})
	if len(r.Models) != 2 || r.Models[0].ID != models.ANECohereNano || r.Choice != 0 || r.Choices[0] != "Nano (recommended)" ||
		!r.Models[0].CanDownload || !strings.Contains(r.Models[0].Size, "download") || !strings.HasPrefix(r.Status, "Download the chosen model") {
		t.Errorf("not downloaded: %+v", r)
	}
	r = row(func(c *settingsExperimentalStateInput) {
		c.Features.Meeting.PowerSavingModel = models.ANECohere2B
		c.ANEStatus[models.ANECohere2B] = models.Status{Downloading: true, Done: 1, Total: 4}
		c.ANEStatus[models.ANECohereNano] = models.Status{Err: errors.New("offline")}
	})
	if r.Choice != 1 || !r.Models[1].CanCancel || r.Models[1].Progress != 0.25 || !r.Models[0].CanDownload || r.Models[0].Error == "" {
		t.Errorf("2B downloading, Nano failed: %+v", r)
	}
	installed := func(w aneWarm) func(*settingsExperimentalStateInput) {
		return func(c *settingsExperimentalStateInput) {
			c.ANEStatus[models.ANECohereNano], c.ANEWarm = models.Status{Installed: true}, w
		}
	}
	if r := row(installed(aneWarm{loading: true})); !strings.HasPrefix(r.Status, "Preparing") || !r.Models[0].CanDelete {
		t.Errorf("loading: %+v", r)
	}
	if r := row(installed(aneWarm{err: "no ANE"})); !strings.Contains(r.Warning, "no ANE") {
		t.Errorf("load failed: %+v", r)
	}
	if r := row(installed(aneWarm{ready: true})); r.Status != "Meetings are recognised on the Neural Engine." {
		t.Errorf("ready: %+v", r)
	}
}

// Transcribe again with Qwen shows beside Reprocess transcript only while
// meetings use the Neural Engine.
func TestMeetingDetailOffersQwen(t *testing.T) {
	tr := i18n.NewTranslator("en")
	in := meetingDetailStateInput{Meeting: store.Meeting{ID: "m", Status: store.MeetingDone, Audio: "m.m4a"}}
	if s := buildMeetingDetailViewState(tr, in); !s.CanReprocess || s.CanReprocessQwen {
		t.Errorf("on the GPU: %+v", s)
	}
	in.OnNeuralEngine = true
	if s := buildMeetingDetailViewState(tr, in); !s.CanReprocessQwen {
		t.Errorf("on the Neural Engine: %+v", s)
	}
	in.Meeting.Audio = ""
	if s := buildMeetingDetailViewState(tr, in); s.CanReprocessQwen {
		t.Errorf("no recording: %+v", s)
	}
}
