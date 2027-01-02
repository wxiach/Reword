package uiapp

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"reword/internal/asr"
	"reword/internal/doubletap"
	"reword/internal/icons"
	"reword/internal/providers"
	"reword/internal/shortcut"
)

// ==================== Main Settings Rows for Voice ====================

func (s *SettingsController) voiceShortcutRowContent(c *ui.Context, pal Palette) {
	settingsRow(c, pal).Children(func() {
		rowLabel(c, "语音输入快捷键", pal)

		if s.recordingVoice {
			s.voiceShortcutRecorder(c, pal)
		} else {
			acc := strings.TrimSpace(s.Settings.Voice.Shortcut)
			display := shortcut.FormatDisplay(acc, s.Platform)
			warnDot := !s.VoiceShortcutStatus.Registered
			if s.shortcutFieldButton(c, "voice-shortcut-trigger", display, acc == "", warnDot, pal) {
				s.SetVoiceRecording(true)
			}
		}
	})

	if !s.VoiceShortcutStatus.Registered && s.VoiceShortcutStatus.Error != "" {
		padX := rowPadX(pal.IsMac)
		ui.Row(c).Padding(0, padX, 12, padX).Children(func() {
			ui.Text(c, s.VoiceShortcutStatus.Error).FontSize(11.5).TextColor(pal.StatusWarn).Grow(1).MinWidth(0).MaxLines(2)
		})
	}
}

func (s *SettingsController) voiceShortcutRecorder(c *ui.Context, pal Palette) {
	h := float32(30)
	rad := float32(4)
	padX := float32(11)
	if pal.IsMac {
		h = 28
		rad = 8
		padX = 10
	}
	rec := ui.Row(c.Key("voice-shortcut-recorder")).
		Bind(&s.voiceRecorderHandle).
		Height(h).MaxWidth(220).Padding(0, padX).Radius(rad).
		AlignItems(ui.Center).Justify(ui.End).Shrink(0).
		Background(pal.AccentSoft).
		Border(0.85, pal.Accent).
		Shadow(0, 0, 0, 1.5, pal.AccentRing).
		Focusable().AutoFocus().
		HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				s.SetVoiceRecording(false)
				return true
			}
			if ev.Key == ui.KeyBackspace && ev.Mods == 0 {
				s.SetVoiceRecording(false)
				if s.Callbacks.OnVoiceShortcutChange != nil {
					s.Callbacks.OnVoiceShortcutChange("")
				}
				return true
			}
			if hk := inputEventToHoldKey(ev); hk != "" {
				s.SetVoiceRecording(false)
				if s.Callbacks.OnVoiceShortcutChange != nil {
					s.Callbacks.OnVoiceShortcutChange(doubletap.MakeHold(hk))
				}
				return true
			}
			return true
		})

	rec.Children(func() {
		cjkEllipsisText(c, "按下修饰键或 F1–F12…").FontSize(12.5).FontWeight(400).TextColor(pal.AccentInkSoft).SingleLine()
	})
	if rec.FocusLeft() {
		s.SetVoiceRecording(false)
	}
}

func asrProviderIconColor(id asr.ProviderID, pal Palette, active bool, hovered bool) ui.Color {
	if active {
		return pal.AccentInk
	}
	if accent, ok := icons.ASRProviderAccent(id, pal.Dark); ok {
		return accent
	}
	if hovered {
		return pal.InkPrimary
	}
	return pal.InkPrimary.Alpha(0.86)
}

func (s *SettingsController) voiceNavRow(c *ui.Context, pal Palette) {
	vcfg := s.Settings.Voice
	spec := asr.GetProvider(vcfg.ProviderID)

	dotColor := pal.StatusOk
	summaryColor := pal.InkSecondary
	unconfigured := false
	var summaryText string
	switch vcfg.ProviderID {
	case asr.ProviderVolcengine:
		if !vcfg.HasVolcAPIKey {
			dotColor = pal.StatusWarnDot
			summaryText = spec.Label + " · 未配置密钥"
			summaryColor = pal.StatusWarn
			unconfigured = true
		} else {
			ver := "豆包 2.0"
			if strings.Contains(vcfg.VolcResourceID, "bigasr") {
				ver = "豆包 1.0"
			}
			summaryText = spec.Label + " · " + ver
		}
	default:
		if !vcfg.HasDeepSeekKey {
			dotColor = pal.StatusWarnDot
			summaryText = spec.Label + " · 未配置密钥"
			summaryColor = pal.StatusWarn
			unconfigured = true
		} else {
			summaryText = spec.Label + " · 复用密钥"
		}
	}

	summaryFontSize := float32(13.5)
	summaryIconSize := float32(14.5)
	if pal.IsMac {
		summaryFontSize = 12.5
		summaryIconSize = 13.5
	}
	iconInk := asrProviderIconColor(vcfg.ProviderID, pal, false, true)
	if unconfigured {
		iconInk = iconInk.Alpha(0.78)
	}

	navRow := ui.ButtonBase(c.Key("nav-voice")).
		FillWidth().MinHeight(float32(settingsRowHeight(pal.IsMac))).Padding(0, rowPadX(pal.IsMac)).Gap(12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).Label("语音转文字")
	chevInk := pal.InkMuted
	if navRow.Hovered() {
		navRow.Background(pal.SubtleHover)
		chevInk = pal.InkSecondary
	}
	navRow.Children(func() {
		rowLabel(c, "语音转文字", pal)
		ui.Row(c).Gap(7).AlignItems(ui.Center).Justify(ui.End).Grow(1).MinWidth(0).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
			ui.Row(c).Gap(5.5).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				ui.Icon(c, icons.ASRProvider(vcfg.ProviderID)).Size(summaryIconSize, summaryIconSize).TextColor(iconInk).Shrink(0)
				cjkEllipsisText(c, summaryText).FontSize(summaryFontSize).FontWeight(400).TextColor(summaryColor).SingleLine().Shrink(1).MinWidth(0)
			})
			ui.Icon(c, icons.ChevronRight).Size(13, 13).TextColor(chevInk).Shrink(0)
		})
	})
	if navRow.Clicked() {
		s.OpenVoice(false)
	}
}

// ==================== Sub-page: 语音转文字 ====================

func (s *SettingsController) voicePage(c *ui.Context, pal Palette) {
	s.subPageHeader(c, pal, "语音转文字", "voice-back")

	padTop := float32(10)
	padX := float32(20)
	padBottom := float32(20)
	sectionGap := float32(16)
	if pal.IsMac {
		padTop = 10
		padX = 18
		padBottom = 18
		sectionGap = 14
	}

	ui.Scroll(c.Key("voice-scroll")).
		TrackScroll(&s.voiceScroll).
		Grow(1).MinHeight(0).FillWidth().
		ScrollbarInsets(padTop, 1.5, padBottom, 0).
		ScrollbarStyle(settingsScrollbarStyle(pal)).
		Children(func() {
			ui.Column(c).FillWidth().Padding(padTop, padX, padBottom, padX).Gap(sectionGap).Children(func() {
				s.voiceProviderPillsSection(c, pal)
				s.voiceProviderConfigSection(c, pal)
				s.voiceHardwareSection(c, pal)
			})
		})
}

func (s *SettingsController) voiceProviderPillsSection(c *ui.Context, pal Palette) {
	headerGap := float32(10)
	pillH := float32(34)
	pillPadL := float32(12)
	pillPadR := float32(14)
	pillGap := float32(8)
	pillRad := float32(4)
	pillFont := float32(13)
	dotSize := float32(5)
	borderW := float32(0.8)
	if pal.IsMac {
		headerGap = 8
		pillH = 30
		pillPadL = 12
		pillPadR = 13
		pillGap = 8
		pillRad = 9
		pillFont = 12.5
		borderW = 0.6
	}

	activeID := s.Settings.Voice.ProviderID
	subtitle := "整段上传 · 复用 DeepSeek 密钥"
	if activeID == asr.ProviderVolcengine {
		subtitle = "WebSocket 流式 · 豆包大模型"
	}

	ui.Column(c).FillWidth().Gap(headerGap).Children(func() {
		ui.Row(c).FillWidth().Padding(0, 2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Text(c, "语音识别服务").FontSize(12.5).FontWeight(500).TextColor(pal.InkSecondary).SingleLine().Shrink(0)
			ui.Text(c, subtitle).FontSize(11.5).FontWeight(400).TextColor(pal.InkMuted).SingleLine().Shrink(1).MinWidth(0)
		})

		ui.Row(c).FillWidth().Gap(pillGap).Children(func() {
			for _, spec := range asr.AllProviders {
				active := spec.ID == activeID
				configured := (spec.ID == asr.ProviderDeepSeek && s.Settings.Voice.HasDeepSeekKey) ||
					(spec.ID == asr.ProviderVolcengine && s.Settings.Voice.HasVolcAPIKey)

				pill := ui.ButtonBase(c.Key("asr-pill-"+string(spec.ID))).
					Height(pillH).Radius(pillRad).Padding(0, pillPadR, 0, pillPadL).Gap(6).
					AlignItems(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer).Label(spec.Label)
				hovered := pill.Hovered()

				var textInk, dotColor ui.Color
				if active {
					bg := pal.Accent
					if hovered {
						bg = pal.AccentHover
					}
					pill.Background(bg)
					if pal.IsMac && pal.Dark {
						pill.Border(borderW, pal.AccentTop)
					} else {
						pill.Border(borderW, bg)
					}
					textInk = pal.AccentInk
					if !pal.IsMac && pal.Dark {
						dotColor = ui.Hex("#0f7b0f")
					} else {
						dotColor = ui.Hex("#7ee787")
					}
				} else {
					bg := pal.CardBg
					if hovered {
						bg = pal.ControlHover
					}
					pill.Background(bg)
					if pal.IsMac {
						pill.Border(borderW, pal.CardBorder)
					} else {
						pill.Border(borderW, pal.ControlBorder)
					}
					textInk = pal.InkPrimary
					dotColor = pal.StatusOk
				}

				iconInk := asrProviderIconColor(spec.ID, pal, active, hovered)
				weight := 400
				if active {
					weight = 500
				}
				pill.Children(func() {
					ui.Icon(c, icons.ASRProvider(spec.ID)).Size(14.5, 14.5).TextColor(iconInk).Shrink(0)
					ui.Text(c, spec.Label).FontSize(pillFont).FontWeight(weight).TextColor(textInk).SingleLine()
					if configured {
						ui.Box(c).Size(dotSize, dotSize).Radius(dotSize / 2).Background(dotColor).Shrink(0)
					}
				})
				if pill.Clicked() && !active && s.Callbacks.OnVoiceProviderChange != nil {
					s.Callbacks.OnVoiceProviderChange(spec.ID)
				}
			}
		})
	})
}

func (s *SettingsController) voiceProviderConfigSection(c *ui.Context, pal Palette) {
	if s.Settings.Voice.ProviderID == asr.ProviderVolcengine {
		if pal.IsMac {
			cardBox(c, pal).Children(func() {
				s.volcAPIKeyBlock(c, pal)
				rowDivider(c, pal)
				s.volcResourceBlock(c, pal)
			})
		} else {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				cardBox(c, pal).Children(func() {
					s.volcAPIKeyBlock(c, pal)
				})
				cardBox(c, pal).Children(func() {
					s.volcResourceBlock(c, pal)
				})
			})
		}
		return
	}

	// DeepSeek ASR reuses the DeepSeek API Key configured in PageModel.
	cardBox(c, pal).Children(func() {
		padV := float32(14)
		padX := rowPadX(pal.IsMac)
		ui.Column(c).FillWidth().Padding(padV, padX, padV, padX).Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
				if s.Settings.Voice.HasDeepSeekKey {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
						ui.Box(c).Size(6.5, 6.5).Radius(3.25).Background(pal.StatusOk).Shrink(0)
						ui.Text(c, "已复用润色模型中的 DeepSeek 密钥").FontSize(13).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
					})

					btnH := float32(28)
					rad := float32(4)
					if pal.IsMac {
						btnH = 26
						rad = 7
					}
					btn := ui.ButtonBase(c.Key("ds-asr-test")).
						Height(btnH).Radius(rad).Padding(0, 11).Center().Shrink(0).
						Background(pal.ControlBg).Cursor(ui.CursorPointer).Label("测试连接")
					if !pal.IsMac {
						applyWin11ControlBorder(btn, pal, false, false)
					} else {
						btn.Border(0.6, pal.ControlBorder)
					}
					if btn.Hovered() && !s.DeepSeekASRTesting {
						btn.Background(pal.ControlHover)
					}
					btn.Children(func() {
						if s.DeepSeekASRTesting {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								drawSizedSpinner(c, "ds-asr-spin", 11, pal.InkMuted)
								ui.Text(c, "验证中").FontSize(12).TextColor(pal.InkMuted).SingleLine()
							})
						} else {
							ui.Text(c, "测试连接").FontSize(12).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
						}
					})
					if btn.Clicked() && !s.DeepSeekASRTesting && s.Callbacks.OnTestDeepSeekASR != nil {
						s.Callbacks.OnTestDeepSeekASR()
					}
				} else {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
						ui.Box(c).Size(6.5, 6.5).Radius(3.25).Background(pal.StatusWarnDot).Shrink(0)
						ui.Text(c, "请先配置 DeepSeek API 密钥").FontSize(13).FontWeight(400).TextColor(pal.StatusWarn).SingleLine()
					})

					btnH := float32(28)
					rad := float32(4)
					if pal.IsMac {
						btnH = 26
						rad = 7
					}
					btn := ui.ButtonBase(c.Key("ds-asr-goto-model")).
						Height(btnH).Radius(rad).Padding(0, 11).Center().Shrink(0).
						Background(pal.ControlBg).
						Cursor(ui.CursorPointer).Label("去配置")
					if !pal.IsMac {
						applyWin11ControlBorder(btn, pal, false, false)
					} else {
						btn.Border(0.6, pal.ControlBorder)
					}
					if btn.Hovered() {
						btn.Background(pal.ControlHover)
					}
					btn.Children(func() {
						ui.Text(c, "去配置").FontSize(12).TextColor(pal.InkPrimary).SingleLine()
					})
					if btn.Clicked() {
						if s.Settings.API.ProviderID != providers.ProviderDeepSeek && s.Callbacks.OnProviderChange != nil {
							s.Callbacks.OnProviderChange(providers.ProviderDeepSeek)
						}
						s.OpenModel(false)
						s.FocusAPIKey()
					}
				}
			})

			if s.DeepSeekASRStatus != "" {
				col := pal.StatusOk
				if s.DeepSeekASRError {
					col = pal.StatusErr
				}
				ui.Text(c, s.DeepSeekASRStatus).FontSize(11.5).TextColor(col).MaxLines(2)
			}
		})
	})
}

func (s *SettingsController) volcAPIKeyBlock(c *ui.Context, pal Palette) {
	s.VolcKey.Render(c, pal, keyEditorSpec{
		Title:              "火山引擎 API 密钥",
		BoxKey:             "volc-key-box",
		InputKeyPrefix:     "volc-key-inp",
		InputLabel:         "火山密钥",
		DefaultPlaceholder: "填入火山豆包语音 API Key",
		ClearKey:           "clear-volc-key",
		ClearLabel:         "清除火山密钥",
		EyeKey:             "toggle-volc-eye",
		SpinnerKey:         "volc-key-spinner",
		ForceSaveKey:       "force-save-volc",
		UndoKey:            "undo-clear-volc-key",
		HasSavedKey:        s.Settings.Voice.HasVolcAPIKey,
		SavedHint:          s.Settings.Voice.VolcAPIKeyHint,
		OnCommit:           s.Callbacks.OnCommitVolcAPIKey,
		OnClear:            s.Callbacks.OnClearVolcAPIKey,
		OnUndoClear:        s.Callbacks.OnUndoClearVolcAPIKey,
		OnReveal:           s.Callbacks.OnRevealVolcAPIKey,
	})
}

func (s *SettingsController) volcResourceBlock(c *ui.Context, pal Palette) {
	padTop, padX, padBot, gap := float32(14), float32(16), float32(16), float32(8)
	labelSize := float32(13)
	if pal.IsMac {
		padTop, padX, padBot, gap = 13, 16, 15, 7
		labelSize = 12.5
	}

	ui.Column(c).FillWidth().Padding(padTop, padX, padBot, padX).Gap(gap).Children(func() {
		ui.Text(c, "模型版本").FontSize(labelSize).FontWeight(500).TextColor(pal.InkSecondary).SingleLine()
		opts := make([]selectOption, len(asr.VolcResourceOptions))
		for i, o := range asr.VolcResourceOptions {
			opts[i] = selectOption{Value: o.ID, Label: o.Label}
		}
		chosen := s.Settings.Voice.VolcResourceID
		if !asr.IsValidVolcResource(chosen) {
			chosen = asr.DefaultVolcResourceID
		}
		display := asr.VolcResourceLabel(chosen)
		if s.nativeSelect(c, "volc-res-select", &chosen, &s.VolcResourceMenuOpen, display, opts, pal, false, true, nil) {
			if chosen != s.Settings.Voice.VolcResourceID && s.Callbacks.OnVolcResourceChange != nil {
				s.Callbacks.OnVolcResourceChange(chosen)
			}
		}
	})
}

func (s *SettingsController) voiceHardwareSection(c *ui.Context, pal Palette) {
	cardBox(c, pal).Children(func() {
		// Row 1: 麦克风选择 + 实时音量电平条
		padTop, padX, padBot := float32(12), rowPadX(pal.IsMac), float32(12)
		ui.Column(c).FillWidth().Padding(padTop, padX, padBot, padX).Gap(10).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
				rowLabel(c, "麦克风", pal)

				devs := s.InputDevices
				if len(devs) == 0 {
					devs = nil
				}
				opts := make([]selectOption, 0, max(1, len(devs)))
				chosen := s.Settings.Voice.InputDeviceID
				display := "跟随系统默认"
				if len(devs) == 0 {
					opts = append(opts, selectOption{Value: "", Label: "跟随系统默认"})
				} else {
					for _, d := range devs {
						opts = append(opts, selectOption{Value: d.ID, Label: d.Name})
						if d.ID == chosen {
							display = d.Name
						}
					}
				}

				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					if s.nativeSelect(c, "mic-device-select", &chosen, &s.MicDeviceMenuOpen, display, opts, pal, false, false, func() {
						if s.Callbacks.OnRefreshVoiceDevices != nil {
							s.Callbacks.OnRefreshVoiceDevices()
						}
					}) {
						if chosen != s.Settings.Voice.InputDeviceID && s.Callbacks.OnVoiceDeviceChange != nil {
							s.Callbacks.OnVoiceDeviceChange(chosen)
						}
					}
				})
			})

			// Live microphone level bar
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Mic).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
				if s.MicError != "" {
					ui.Text(c, s.MicError).FontSize(11.5).TextColor(pal.StatusWarn).Grow(1).MinWidth(0).SingleLine()
				} else {
					drawMicLevelMeter(c, pal, s.MicLevel)
				}
			})
		})

		rowDivider(c, pal)

		// Row 2: 录音提示音
		settingsRow(c, pal).Children(func() {
			rowLabel(c, "录音提示音", pal)
			val := s.Settings.Voice.SoundFeedback
			if platformSwitch(c, "sw-voice-sound", &val, "录音提示音", pal) {
				if s.Callbacks.OnVoiceSoundChange != nil {
					s.Callbacks.OnVoiceSoundChange(val)
				}
			}
		})
	})
}

func drawMicLevelMeter(c *ui.Context, pal Palette, level float32) {
	meter := ui.Box(c.Key("mic-level-meter")).Grow(1).Height(6).Radius(3).Shrink(1).MinWidth(0)
	smooth := meter.Animate("lvl", level, 65*time.Millisecond)
	meter.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, pal.SubtleBg, 3)
		lvl := smooth
		if lvl < 0 {
			lvl = 0
		}
		if lvl > 1 {
			lvl = 1
		}
		if lvl > 0.01 {
			w := r.W * lvl
			if w < 6 {
				w = 6
			}
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, pal.Accent, 3)
		}
	})
}
