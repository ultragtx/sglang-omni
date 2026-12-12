package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/sgl-project/sglang-omni/Voxt/internal/asr/ane"
	"github.com/sgl-project/sglang-omni/Voxt/internal/core"
	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
	"github.com/sgl-project/sglang-omni/Voxt/internal/meeting"
)

// Meetings on the Neural Engine, to save power: with VOXTNEW_ANE_MODEL set to
// Cohere Transcribe 2's Core ML models, voxtnew-ane recognises both tracks
// of a meeting while it records and what they left when it stops; no speech
// model loads on the GPU, and the system track has no speaker labels.
const aneModelEnv = "VOXTNEW_ANE_MODEL"

// aneIdle is how long voxtnew-ane stays up after its last stream: a later
// start reads Core ML's cache in about a second.
const aneIdle = 2 * time.Minute

// newMeetingANE is the Neural Engine for meetings, nil when it is not set
// up or voxtnew-ane is not beside the helper.
func (a *app) newMeetingANE() *ane.Engine {
	dir := os.Getenv(aneModelEnv)
	if dir == "" || a.host == nil || a.host.bin == "" {
		return nil
	}
	bin := filepath.Join(filepath.Dir(a.host.bin), ane.BinName)
	if _, err := os.Stat(bin); err != nil {
		a.meetingLog(core.SeverityWarning, "neural engine: "+err.Error())
		return nil
	}
	return &ane.Engine{Bin: bin, Dir: dir, Idle: aneIdle, Log: func(s string) {
		a.meetingLog(core.SeverityInfo, "neural engine: "+s)
	}}
}

// warmMeetingANE loads the models in the background, so that the first
// meeting after a new build does not wait while Core ML compiles them.
func (a *app) warmMeetingANE() {
	e := a.meetANE
	if e == nil {
		return
	}
	a.async(func() {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := e.Start(ctx); err != nil {
			a.meetingLog(core.SeverityWarning, "neural engine: "+err.Error())
			return
		}
		a.meetingLog(core.SeverityInfo, "neural engine: models loaded from "+e.Dir+" in "+time.Since(start).Round(time.Millisecond).String())
	})
}

// meetingANEASR is a track's recognition on the Neural Engine: live and
// final, in the meeting's language; the model takes no prompt or terms.
func (a *app) meetingANEASR(e *ane.Engine) meeting.TrackASR {
	l := a.meetingLang()
	ta := meeting.TrackASR{Caps: e.Caps(), Streamer: e, File: e, Lang: l}
	ta.StreamReq.Lang = l
	ta.Pieces, _ = e.Pieces(ta.StreamReq.PieceTuning)
	ta.Script = meetingScript(a.prefs, i18n.Locale(), readingLanguages())
	ta.VADModel = a.meetingVAD()
	return ta
}

func (a *app) meetingLog(level core.Severity, msg string) {
	a.logs.Append(core.LogEntry{Time: time.Now(), Source: meetingLogSource, Level: level, Message: msg})
}
