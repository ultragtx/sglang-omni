package main

// Settings → Experimental (/settings/experimental): features that are
// still experiments, with their shortcuts and usage notes.

import (
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/sgl-project/sglang-omni/Voxt/internal/i18n"
)

type settingsExperimentalLocalUI struct {
	sessionsOn     bool
	powerSaving    bool
	aneModel       int
	sessions       [4]keyRow
	sessionEditing [4]bool
}

func experimentalSettings(c *ui.Context, state settingsExperimentalViewState, actions settingsExperimentalActions, local *settingsExperimentalLocalUI) {
	t := c.Theme()
	settingRow(c, "ex-sessions", i18n.T("Sessions (experimental)"), i18n.T("Each session keeps its own card and conversation. The session row on the card, the Rewrite card included, switches sessions, adds one with +, deletes the current one with × and renames one on a double-click; the menu bar lists them too. Privacy's history keeps sessions and their titles after a restart."), func() {
		if ui.Switch(c.Key("ex-sessions-switch"), &local.sessionsOn).Label(i18n.T("Sessions (experimental)")).Changed() {
			actions.setSessionsOn(local.sessionsOn)
		}
	})
	if state.SessionsUnsaved {
		notice(c, "ex-sessions-unsaved", noticeWarn,
			i18n.T("History is off, so sessions end when Voxt quits. Turn on Keep a history in Privacy to keep them."),
			"", func() {
				if ui.Button(c.Key("ex-open-privacy"), i18n.T("Open Privacy")).Clicked() {
					actions.openShortcutFeature("/settings/privacy")
				}
			}, nil)
	}
	for n := range state.Sessions {
		if !state.SessionsOn {
			break
		}
		slot := &state.Sessions[n]
		i := slot.Slot
		settingRowUnder(c, "ex-session-"+strconv.Itoa(i+1), slot.Title, "", func() {
			if local.sessionEditing[i] {
				keysField(c, &local.sessions[i], slot.Title, func(keys string) {
					actions.setSessionKeys(i, keys)
					local.sessionEditing[i] = false
				}, slot.Recorder, actions)
				return
			}
			ui.Row(c).Gap(px(t, sp2)).AlignItems(ui.Center).Children(func() {
				kbd(c, slot.Recorder.DisplayedKeys)
				if ghostButton(c.Key("change"), i18n.T("Change…")).Clicked() {
					local.sessionEditing[i] = true
					local.sessions[i] = keyRow{}
				}
			})
		})
		if len(slot.Problems) > 0 {
			problemLines(c, slot.Problems)
		}
	}
	powerSavingSettings(c, state.PowerSaving, actions, local)
	tuningSettings(c, state.Tuning, actions) // settings_tuning_view.go
}

// powerSavingSettings: Power-saving meetings' switch; while it is on, the
// model picker, each model's download and Delete, and how the chosen one
// loads.
func powerSavingSettings(c *ui.Context, state powerSavingViewState, actions settingsExperimentalActions, local *settingsExperimentalLocalUI) {
	t := c.Theme()
	settingRow(c, "ex-power-saving", i18n.T("Power-saving meetings (experimental)"), i18n.T("Meetings are recognised on the Neural Engine with Cohere Transcribe 2 instead of the speech model on the GPU, which uses less power. Speaker labels and the dictionary are not used, and recognition makes more errors on names and terms; Transcribe again with Qwen in a meeting's ••• menu recognises it again with the speech model."), func() {
		if ui.Switch(c.Key("ex-power-saving-switch"), &local.powerSaving).Label(i18n.T("Power-saving meetings (experimental)")).Changed() {
			actions.setMeetingPowerSaving(local.powerSaving)
		}
	})
	if !state.On {
		if state.Warning != "" {
			notice(c, "ex-power-saving-warning", noticeWarn, state.Warning, "", nil, nil)
		}
		return
	}
	ui.Column(c).Gap(px(t, sp2)).Children(func() {
		if len(state.Choices) > 1 && ui.Segmented(c.Key("ex-ane-model"), &local.aneModel, state.Choices...).Label(i18n.T("Model")).Changed() {
			actions.setMeetingANEModel(state.Models[local.aneModel].ID)
		}
		for _, m := range state.Models {
			aneModelRow(c, m, actions)
		}
		if state.Status != "" {
			caption(c, state.Status)
		}
		if state.Warning != "" {
			notice(c, "ex-power-saving-warning", noticeWarn, state.Warning, "", nil, nil)
		}
	})
}

// aneModelRow: a model's name and what it is good for, its download's
// state, and Download, Cancel or Delete.
func aneModelRow(c *ui.Context, m aneModelViewState, actions settingsExperimentalActions) {
	t := c.Theme()
	ui.Column(c.Key("ex-ane-" + m.ID)).Gap(px(t, sp1)).Children(func() {
		ui.Row(c).Gap(px(t, sp2)).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.Name).Grow(1)
			if m.CanDownload && ui.Button(c.Key("download"), i18n.T("Download")).Clicked() {
				actions.downloadMeetingANE(m.ID)
			}
			if m.CanCancel && ghostButton(c.Key("cancel"), i18n.T("Cancel")).Clicked() {
				actions.cancelMeetingANE(m.ID)
			}
			if m.CanDelete && ghostButton(c.Key("delete"), i18n.T("Delete model")).Clicked() {
				actions.deleteMeetingANE(m.ID)
			}
		})
		caption(c, m.About)
		caption(c, m.Size)
		if m.CanCancel {
			ui.Progress(c, m.Progress)
		}
		if m.Error != "" {
			notice(c, "error", noticeWarn, m.Error, "", nil, nil)
		}
	})
}
