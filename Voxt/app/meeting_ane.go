package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	fammodels "github.com/hehehai/actnowkit/models"
	"github.com/sgl-project/sglang-omni/Voxt/internal/asr/ane"
	"github.com/sgl-project/sglang-omni/Voxt/internal/core"
	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
	"github.com/sgl-project/sglang-omni/Voxt/internal/meeting"
	"github.com/sgl-project/sglang-omni/Voxt/internal/models"
	"github.com/sgl-project/sglang-omni/Voxt/internal/settings"
)

// Power-saving meetings (Settings → Experimental): voxtnew-ane recognises
// both tracks of a meeting on the Neural Engine with Cohere Transcribe 2
// (models.ANECohere), live and in the final pass; no speech model loads on
// the GPU, and the system track has no speaker labels. VOXTNEW_ANE_MODEL, a
// folder of compiled models, turns it on without the switch or the download.
const aneModelEnv = "VOXTNEW_ANE_MODEL"

// aneIdle is how long voxtnew-ane stays up after its last stream: a later
// start reads Core ML's cache in about a second.
const aneIdle = 2 * time.Minute

// meetingANEState is the engine meetings use. The meetings' goroutines ask
// for it (meetingTrackASR) while the settings change it, hence the lock;
// warm is the UI's, main thread only.
type meetingANEState struct {
	aneMu  sync.Mutex
	aneEng *ane.Engine
	// aneBin is voxtnew-ane beside the helper, "" when the build has none
	// (openMeetings looks once).
	aneBin string
	warm   aneWarm
}

// aneWarm is the first load of the models onto the Neural Engine: Core ML
// compiles a download's packages and specialises them for this Mac.
type aneWarm struct {
	loading, ready bool
	err            string
}

// qwenPass marks a final pass that recognises with the speech model even
// when meetings use the Neural Engine (Transcribe again with Qwen).
type qwenPass struct{}

// meetingANESetup is the models' folder and where their packages compile:
// VOXTNEW_ANE_MODEL's folder, else the switch's download once installed;
// "" when meetings use the speech model.
func (a *app) meetingANESetup() (dir, compiled string) {
	if dir := os.Getenv(aneModelEnv); dir != "" {
		return dir, ""
	}
	if !a.prefs.Features.Meeting.PowerSaving || a.models == nil || !a.models.Installed(models.ANECohere) {
		return "", ""
	}
	m, _ := models.Lookup(models.ANECohere)
	return filepath.Join(a.models.Dir(models.ANECohere), models.ANECohereDir), filepath.Join(a.aneCompiledRoot(), m.Revision[:12])
}

// aneCompiledRoot holds the compiled packages, one folder per revision.
func (a *app) aneCompiledRoot() string { return filepath.Join(a.dataDir(), "ane") }

// meetingANE is the Neural Engine meetings use, nil when they use the
// speech model. A change of setup drops the old engine, which stops
// itself once its streams end (aneIdle).
func (a *app) meetingANE() *ane.Engine {
	dir, compiled := a.meetingANESetup()
	a.aneMu.Lock()
	defer a.aneMu.Unlock()
	if dir == "" || a.aneBin == "" {
		a.aneEng = nil
		return nil
	}
	if e := a.aneEng; e != nil && e.Dir == dir && e.Compiled == compiled {
		return e
	}
	a.aneEng = &ane.Engine{Bin: a.aneBin, Dir: dir, Compiled: compiled, Idle: aneIdle, Log: func(s string) {
		a.meetingLog(core.SeverityInfo, "neural engine: "+s)
	}}
	return a.aneEng
}

// meetingANEOn: meetings use the Neural Engine (memory only, for the views).
func (a *app) meetingANEOn() bool {
	dir, _ := a.meetingANESetup()
	return dir != "" && a.aneBinFound()
}

// aneBinFound: this build has voxtnew-ane (findMeetingANE).
func (a *app) aneBinFound() bool {
	a.aneMu.Lock()
	defer a.aneMu.Unlock()
	return a.aneBin != ""
}

// findMeetingANE looks once for voxtnew-ane beside the helper.
func (a *app) findMeetingANE() {
	if a.host == nil || a.host.bin == "" {
		return
	}
	bin := filepath.Join(filepath.Dir(a.host.bin), ane.BinName)
	if _, err := os.Stat(bin); err != nil {
		a.meetingLog(core.SeverityWarning, "neural engine: "+err.Error())
		return
	}
	a.aneMu.Lock()
	a.aneBin = bin
	a.aneMu.Unlock()
}

// warmMeetingANE loads the models in the background, so that a meeting
// does not wait while Core ML compiles them (minutes after a download or a
// new build, about a second after).
func (a *app) warmMeetingANE() {
	e := a.meetingANE()
	if e == nil || a.warm.loading {
		return
	}
	a.warm = aneWarm{loading: true}
	a.async(func() {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := e.Start(ctx)
		a.post(func() {
			a.warm = aneWarm{ready: err == nil}
			if err != nil {
				a.warm.err = err.Error()
				a.meetingLog(core.SeverityWarning, "neural engine: "+err.Error())
			} else {
				a.meetingLog(core.SeverityInfo, "neural engine: models loaded from "+e.Dir+" in "+time.Since(start).Round(time.Millisecond).String())
			}
		})
	})
}

// setMeetingPowerSaving turns power-saving meetings on or off; on with the
// model installed loads it.
func (a *app) setMeetingPowerSaving(on bool) {
	a.updateSettings(func(s *settings.Settings) { s.Features.Meeting.PowerSaving = on })
	if !on {
		a.meetingANE() // drops the engine
		a.warm = aneWarm{}
		return
	}
	a.warmMeetingANE()
}

// downloadMeetingANE downloads the Neural Engine's model and its VAD.
func (a *app) downloadMeetingANE() { a.downloadModel(models.ANECohere) }

// cancelMeetingANE stops that download; what came is kept.
func (a *app) cancelMeetingANE() { a.cancelModel(models.ANECohere) }

// deleteMeetingANE removes the model from VoxtNew, and its compiled
// packages.
func (a *app) deleteMeetingANE() {
	a.aneMu.Lock()
	e := a.aneEng
	a.aneEng = nil
	a.aneMu.Unlock()
	if e != nil {
		e.Close() // its files go
	}
	a.warm = aneWarm{}
	a.deleteModel(models.ANECohere, fammodels.ThisApp)
	root := a.aneCompiledRoot()
	a.async(func() {
		if err := os.RemoveAll(root); err != nil {
			a.meetingLog(core.SeverityWarning, "neural engine: "+err.Error())
		}
	})
}

// meetingANEInstalled loads the model once its download ends with the
// switch on (modelsChanged).
func (a *app) meetingANEInstalled(before map[string]models.Status) {
	if !before[models.ANECohere].Installed && a.modelStatus[models.ANECohere].Installed {
		a.warmMeetingANE()
	}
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

// closeMeetingANE stops voxtnew-ane as the app quits.
func (a *app) closeMeetingANE() {
	a.aneMu.Lock()
	defer a.aneMu.Unlock()
	if a.aneEng != nil {
		a.aneEng.Close()
	}
}

func (a *app) meetingLog(level core.Severity, msg string) {
	a.logs.Append(core.LogEntry{Time: time.Now(), Source: meetingLogSource, Level: level, Message: msg})
}
