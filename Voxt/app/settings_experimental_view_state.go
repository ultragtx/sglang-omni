package main

import (
	"github.com/sgl-project/sglang-omni/Voxt/internal/hotkey"
	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
	"github.com/sgl-project/sglang-omni/Voxt/internal/models"
	"github.com/sgl-project/sglang-omni/Voxt/internal/settings"
	"github.com/sgl-project/sglang-omni/Voxt/internal/uitext"
)

type sessionSlotViewState struct {
	Slot     int                  `json:"slot"` // its index in Features.Sessions
	Title    string               `json:"title"`
	Recorder keyRecorderViewState `json:"recorder"`
	Problems []string             `json:"problems"`
}

type settingsExperimentalViewState struct {
	Sessions   []sessionSlotViewState `json:"sessions"`
	SessionsOn bool                   `json:"sessions_on,omitempty"`
	// SessionsUnsaved: sessions are on with Privacy's history off, so
	// they end when Voxt quits.
	SessionsUnsaved bool `json:"sessions_unsaved,omitempty"`
	// Tuning: the thresholds of settings.Tuning (settings_tuning_state.go).
	Tuning []tuningGroupViewState `json:"tuning"`
	// PowerSaving is Power-saving meetings' row (meeting_ane.go).
	PowerSaving powerSavingViewState `json:"power_saving"`
}

// powerSavingViewState: the switch, where the model is, and its buttons.
type powerSavingViewState struct {
	On bool `json:"on,omitempty"`
	// Status says where the model is; Warning, why it cannot be used.
	Status  string `json:"status,omitempty"`
	Warning string `json:"warning,omitempty"`
	// Progress is the download's share, 0–1, while it downloads.
	Progress    float64 `json:"progress,omitempty"`
	CanDownload bool    `json:"can_download,omitempty"`
	CanCancel   bool    `json:"can_cancel,omitempty"`
	CanDelete   bool    `json:"can_delete,omitempty"`
}

type settingsExperimentalStateInput struct {
	Features          settings.Features
	HelperRecordsKeys bool
	KeepHistory       bool
	Tuning            settings.Tuning
	// PowerSaving: the model's download, the first load, and whether this
	// build has voxtnew-ane.
	ANEStatus models.Status
	ANEWarm   aneWarm
	ANEBin    bool
}

func buildSettingsExperimentalViewState(translator *i18n.Translator, input settingsExperimentalStateInput) settingsExperimentalViewState {
	state := settingsExperimentalViewState{
		SessionsOn:      input.Features.SessionsOn,
		SessionsUnsaved: input.Features.SessionsOn && !input.KeepHistory,
		Tuning:          buildTuningViewState(translator, input.Tuning),
		PowerSaving:     buildPowerSavingViewState(translator, input),
	}
	for i, id := range hotkey.Sessions {
		if id != hotkey.SessionNext {
			continue // the card's row and the menu bar go to a session; numbers shift as sessions come and go
		}
		recorder := buildKeyRecorderViewState(translator, input.HelperRecordsKeys, input.Features.Sessions[i].Keys)
		if input.Features.Sessions[i].Keys == "" {
			recorder.DisplayedKeys = uitext.HotkeyGlyphs("")
		}
		state.Sessions = append(state.Sessions, sessionSlotViewState{
			Slot:     i,
			Title:    uitext.FeatureTitleFor(translator, id),
			Recorder: recorder,
			Problems: uitext.HotkeyProblemsFor(translator, input.Features, id)[0],
		})
	}
	return state
}

// buildPowerSavingViewState: the download's state (as the speech models'
// rows say it), then the first load's, while the switch is on.
func buildPowerSavingViewState(translator *i18n.Translator, input settingsExperimentalStateInput) powerSavingViewState {
	st, warm := input.ANEStatus, input.ANEWarm
	m, _ := models.Lookup(models.ANECohere)
	state := powerSavingViewState{On: input.Features.Meeting.PowerSaving, Status: modelSizeTextFor(translator, m, st)}
	switch {
	case !input.ANEBin:
		state.Status, state.Warning = "", translator.T("This build cannot run models on the Neural Engine; meetings use the speech model.")
		return state
	case st.Downloading:
		state.CanCancel = true
		if st.Total > 0 {
			state.Progress = float64(st.Done) / float64(st.Total)
		}
		return state
	case !st.Installed:
		state.CanDownload = true
		if st.Err != nil {
			state.Warning, _ = uitext.DownloadErrorTextFor(translator, st.Err)
		}
		return state
	}
	state.CanDelete = true
	if !state.On {
		return state
	}
	switch {
	case warm.loading:
		state.Status = translator.T("Preparing the model for the Neural Engine… The first time after a download takes a few minutes.")
	case warm.err != "":
		state.Warning = translator.T("The Neural Engine could not load the model; meetings use the speech model: %s", warm.err)
	default:
		state.Status = translator.T("Meetings are recognised on the Neural Engine.")
	}
	return state
}
