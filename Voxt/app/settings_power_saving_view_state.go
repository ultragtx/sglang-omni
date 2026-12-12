package main

import (
	"slices"

	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
	"github.com/sgl-project/sglang-omni/Voxt/internal/models"
	"github.com/sgl-project/sglang-omni/Voxt/internal/settings"
	"github.com/sgl-project/sglang-omni/Voxt/internal/uitext"
)

// powerSavingViewState is Power-saving meetings' row (meeting_ane.go): the
// switch, and while it is on the Neural Engine's models to choose from and
// download, and how the chosen one loads.
type powerSavingViewState struct {
	On bool `json:"on,omitempty"`
	// Choices name Models for the model picker; Choice is the chosen one's.
	Choices []string            `json:"choices,omitempty"`
	Choice  int                 `json:"choice,omitempty"`
	Models  []aneModelViewState `json:"models,omitempty"`
	// Status says how the chosen model loads; Warning, why meetings use the
	// speech model.
	Status  string `json:"status,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// aneModelViewState is one Neural Engine model: what it is, where its
// download is, and its buttons.
type aneModelViewState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	About string `json:"about"`
	// Size is the download's state, as the speech models' rows say it.
	Size        string  `json:"size"`
	Progress    float64 `json:"progress,omitempty"`
	Error       string  `json:"error,omitempty"`
	CanDownload bool    `json:"can_download,omitempty"`
	CanCancel   bool    `json:"can_cancel,omitempty"`
	CanDelete   bool    `json:"can_delete,omitempty"`
}

func buildPowerSavingViewState(translator *i18n.Translator, input settingsExperimentalStateInput) powerSavingViewState {
	m := input.Features.Meeting
	state := powerSavingViewState{On: m.PowerSaving}
	if !input.ANEBin {
		state.Warning = translator.T("This build cannot run models on the Neural Engine; meetings use the speech model.")
		return state
	}
	if !state.On {
		return state
	}
	chosen := aneModelID(m)
	for i, x := range aneModels() {
		st := input.ANEStatus[x.ID]
		row := aneModelViewState{ID: x.ID, Name: x.Name, About: aneModelAbout(translator, x), Size: modelSizeTextFor(translator, x, st)}
		switch {
		case st.Downloading:
			row.CanCancel = true
			if st.Total > 0 {
				row.Progress = float64(st.Done) / float64(st.Total)
			}
		case !st.Installed:
			row.CanDownload = true
			if st.Err != nil {
				row.Error, _ = uitext.DownloadErrorTextFor(translator, st.Err)
			}
		default:
			row.CanDelete = true
		}
		state.Choices = append(state.Choices, aneModelChoice(translator, x))
		if x.ID == chosen {
			state.Choice = i
		}
		state.Models = append(state.Models, row)
	}
	warm := input.ANEWarm
	switch {
	case !input.ANEStatus[chosen].Installed:
		state.Status = translator.T("Download the chosen model to recognise meetings on the Neural Engine; until then they use the speech model.")
	case warm.loading:
		state.Status = translator.T("Preparing the model for the Neural Engine… The first time takes about a minute.")
	case warm.err != "":
		state.Warning = translator.T("The Neural Engine could not load the model; meetings use the speech model: %s", warm.err)
	default:
		state.Status = translator.T("Meetings are recognised on the Neural Engine.")
	}
	return state
}

// aneModelChoice is a model's name in the picker.
func aneModelChoice(translator *i18n.Translator, m models.Model) string {
	if m.Default {
		return translator.T("Nano (recommended)")
	}
	return translator.T("2B")
}

// aneModelAbout says what a model is good for, from Voxt's evaluation
// (docs/eval.md).
func aneModelAbout(translator *i18n.Translator, m models.Model) string {
	if m.Default {
		return translator.T("As accurate as 2B in Voxt's evaluation, with half the Neural Engine's time and a quarter of the download.")
	}
	return translator.T("The larger model: it keeps the Neural Engine busy about twice as long.")
}

// aneModelIndex is the chosen model's place in the picker.
func aneModelIndex(m settings.Meeting) int {
	return max(0, slices.IndexFunc(aneModels(), func(x models.Model) bool { return x.ID == aneModelID(m) }))
}
