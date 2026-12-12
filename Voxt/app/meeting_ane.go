package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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
// (a models catalogue model of kind ane: Nano or 2B), live and in the final
// pass; no speech model loads on the GPU, and the system track has no
// speaker labels. VOXTNEW_ANE_MODEL, a folder of compiled models, turns it
// on without the switch or a download.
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

// aneWarm is the chosen model's first load onto the Neural Engine, which
// Core ML specialises for this Mac.
type aneWarm struct {
	loading, ready bool
	err            string
}

// qwenPass marks a final pass that recognises with the speech model even
// when meetings use the Neural Engine (Transcribe again with Qwen).
type qwenPass struct{}

// aneModels are the catalogue's Neural Engine models, the recommended first.
func aneModels() []models.Model {
	var out []models.Model
	for m := range models.All() {
		if m.Kind == models.ANE {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(x, y models.Model) int {
		switch {
		case x.Default == y.Default:
			return 0
		case x.Default:
			return -1
		}
		return 1
	})
	return out
}

// aneModelID is the Neural Engine model meetings use: the setting's, else
// the recommended one.
func aneModelID(m settings.Meeting) string {
	all := aneModels()
	for _, x := range all {
		if x.ID == m.PowerSavingModel {
			return x.ID
		}
	}
	return all[0].ID
}

// meetingANEDir is the models' folder: VOXTNEW_ANE_MODEL's, else the
// chosen model's once the switch is on and it is installed; "" when
// meetings use the speech model.
func (a *app) meetingANEDir() string {
	if dir := os.Getenv(aneModelEnv); dir != "" {
		return dir
	}
	m := a.prefs.Features.Meeting
	if !m.PowerSaving || a.models == nil || !a.models.Installed(aneModelID(m)) {
		return ""
	}
	return a.models.Dir(aneModelID(m))
}

// meetingANE is the Neural Engine meetings use, nil when they use the
// speech model. A change of model drops the old engine, which stops
// itself once its streams end (aneIdle).
func (a *app) meetingANE() *ane.Engine {
	dir := a.meetingANEDir()
	a.aneMu.Lock()
	defer a.aneMu.Unlock()
	if dir == "" || a.aneBin == "" {
		a.aneEng = nil
		return nil
	}
	vadDir := ""
	if a.models != nil {
		vadDir = a.models.Dir(models.VADSilero)
	}
	if e := a.aneEng; e != nil && e.Dir == dir && e.VAD == vadDir {
		return e
	}
	a.aneEng = &ane.Engine{Bin: a.aneBin, Dir: dir, VAD: vadDir, Idle: aneIdle, Log: func(s string) {
		a.meetingLog(core.SeverityInfo, "neural engine: "+s)
	}}
	return a.aneEng
}

// meetingANEOn: meetings use the Neural Engine (memory only, for the views).
func (a *app) meetingANEOn() bool { return a.meetingANEDir() != "" && a.aneBinFound() }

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

// warmMeetingANE loads the chosen model in the background, so that a
// meeting does not wait while Core ML specialises it (a minute or so the
// first time, about a second after).
func (a *app) warmMeetingANE() {
	e := a.meetingANE()
	if e == nil {
		a.warm = aneWarm{}
		return
	}
	if a.warm.loading {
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
				return
			}
			a.meetingLog(core.SeverityInfo, "neural engine: models loaded from "+e.Dir+" in "+time.Since(start).Round(time.Millisecond).String())
		})
	})
}

// setMeetingPowerSaving turns power-saving meetings on or off; on with the
// chosen model installed loads it.
func (a *app) setMeetingPowerSaving(on bool) {
	a.updateSettings(func(s *settings.Settings) { s.Features.Meeting.PowerSaving = on })
	a.warmMeetingANE()
}

// setMeetingANEModel chooses the Neural Engine's model and loads it when it
// is installed.
func (a *app) setMeetingANEModel(id string) {
	a.updateSettings(func(s *settings.Settings) { s.Features.Meeting.PowerSavingModel = id })
	a.warm = aneWarm{}
	a.warmMeetingANE()
}

// downloadMeetingANE downloads a Neural Engine model and its VAD.
func (a *app) downloadMeetingANE(id string) { a.downloadModel(id) }

// cancelMeetingANE stops that download; what came is kept.
func (a *app) cancelMeetingANE(id string) { a.cancelModel(id) }

// deleteMeetingANE removes a Neural Engine model from VoxtNew; the engine
// on it stops first.
func (a *app) deleteMeetingANE(id string) {
	if id == aneModelID(a.prefs.Features.Meeting) {
		a.aneMu.Lock()
		e := a.aneEng
		a.aneEng = nil
		a.aneMu.Unlock()
		if e != nil {
			e.Close()
		}
		a.warm = aneWarm{}
	}
	a.deleteModel(id, fammodels.ThisApp)
}

// meetingANEInstalled loads the chosen model once its download ends with
// the switch on (modelsChanged).
func (a *app) meetingANEInstalled(before map[string]models.Status) {
	id := aneModelID(a.prefs.Features.Meeting)
	if !before[id].Installed && a.modelStatus[id].Installed {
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
	// Each refresh recognises the open sentence again: captions follow its pieces.
	ta.SentencePieces = true
	ta.Script = meetingScript(a.prefs, i18n.Locale(), readingLanguages())
	// Silero runs in voxtnew-ane: nothing of the meeting's on the GPU.
	ta.OwnVAD = true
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
