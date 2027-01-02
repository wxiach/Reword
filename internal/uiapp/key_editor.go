package uiapp

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"reword/internal/icons"
)

// KeyEditorMode is the explicit state machine for inline API key editing so
// impossible combinations (such as verifying while revealed or idle while dirty)
// cannot occur.
type KeyEditorMode uint8

const (
	KeyEditorIdle KeyEditorMode = iota
	KeyEditorRevealed
	KeyEditorEditing
	KeyEditorVerifying
)

type KeyEditor struct {
	Mode          KeyEditorMode
	Draft         string
	Visible       bool
	RevealedSaved string
	JustSaved     bool
	VerifyError   string
	Notice        *KeyNotice

	inputHandle  ui.Handle
	boxHandle    ui.Handle
	session      int
	pendingFocus bool
}

type keyEditorSpec struct {
	Title              string
	BoxKey             string
	InputKeyPrefix     string
	InputLabel         string
	DefaultPlaceholder string
	ClearKey           string
	ClearLabel         string
	EyeKey             string
	SpinnerKey         string
	ForceSaveKey       string
	UndoKey            string

	HasSavedKey bool
	SavedHint   string
	OnCommit    func(rawKey string, skipVerify bool)
	OnClear     func()
	OnUndoClear func()
	OnReveal    func() string
}

func (k *KeyEditor) Reset() {
	k.Mode = KeyEditorIdle
	k.Draft = ""
	k.Visible = false
	k.RevealedSaved = ""
	k.pendingFocus = false
	k.session++
}

func (k *KeyEditor) ResetIfRevealedIdle() {
	if k.Mode == KeyEditorRevealed {
		k.Reset()
	}
}

func (k *KeyEditor) Focus() {
	k.pendingFocus = true
	k.inputHandle.Focus()
}

func (k *KeyEditor) FocusWithin(c *ui.Context) bool {
	return k.inputHandle.Focused(c) || k.boxHandle.FocusWithin(c)
}

func (k *KeyEditor) BeginVerify() {
	k.Mode = KeyEditorVerifying
	k.VerifyError = ""
}

func (k *KeyEditor) FailVerify(errMsg string) {
	if strings.TrimSpace(k.Draft) != "" {
		k.Mode = KeyEditorEditing
	} else {
		k.Mode = KeyEditorIdle
	}
	k.VerifyError = errMsg
}

func (k *KeyEditor) Render(c *ui.Context, pal Palette, spec keyEditorSpec) {
	padTop, padX, padBot, gap := float32(14), float32(16), float32(16), float32(8)
	labelSize := float32(13)
	if pal.IsMac {
		padTop, padX, padBot, gap = 13, 16, 15, 7
		labelSize = 12.5
	}

	verifying := k.Mode == KeyEditorVerifying
	dirty := k.Mode == KeyEditorEditing
	hasRevealed := k.Mode == KeyEditorRevealed

	ui.Column(c).FillWidth().Padding(padTop, padX, padBot, padX).Gap(gap).Children(func() {
		// Line 1: title + inline status / undo feedback beside it.
		ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().MinWidth(0).Children(func() {
			ui.Text(c, spec.Title).FontSize(labelSize).FontWeight(500).TextColor(pal.InkSecondary).SingleLine().Shrink(0)
			if k.VerifyError == "" && k.Notice != nil {
				tone := pal.InkMuted
				if k.Notice.IsError {
					tone = pal.StatusErr
				}
				ui.Row(c).Gap(5).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, k.Notice.Text).FontSize(11.5).FontWeight(400).TextColor(tone).SingleLine()
					if k.Notice.CanUndoKey && spec.OnUndoClear != nil {
						ui.Text(c, "·").FontSize(11.5).TextColor(pal.InkMuted).SingleLine().Shrink(0)
						undo := ui.ButtonBase(c.Key(spec.UndoKey)).KeepFocus().Cursor(ui.CursorPointer).Shrink(0).Label("撤销")
						undo.Children(func() {
							ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.Undo).Size(10.5, 10.5).TextColor(pal.AccentInkSoft)
								t := ui.Text(c, "撤销").FontSize(11.5).TextColor(pal.AccentInkSoft).SingleLine()
								if undo.Hovered() {
									t.Underline()
								}
							})
						})
						if undo.Clicked() {
							spec.OnUndoClear()
						}
					}
				})
			}
		})

		// Line 2: full-width key input box.
		focused := k.FocusWithin(c)
		hasErr := k.VerifyError != ""
		placeholder := spec.DefaultPlaceholder
		if spec.HasSavedKey && spec.SavedHint != "" {
			placeholder = spec.SavedHint
		}

		var box ui.Element
		if pal.IsMac {
			bg := pal.ControlBg
			if focused {
				if pal.Dark {
					bg = ui.RGBA(255, 255, 255, 0.11)
				} else {
					bg = pal.ActiveSegBg
				}
			}
			box = ui.Row(c.Key(spec.BoxKey)).
				Bind(&k.boxHandle).
				FillWidth().Height(30).Radius(8).
				Padding(0, 7, 0, 11).Gap(4).AlignItems(ui.Center).Shrink(0).
				Background(bg)
			if hasErr {
				box.Border(1.2, pal.StatusErr)
			} else if focused {
				box.Border(0.6, pal.Accent).Shadow(0, 0, 0, 2, pal.AccentRing)
			} else {
				box.Border(0.6, pal.ControlBorder)
			}
		} else {
			bg := pal.ControlBg
			if focused {
				bg = pal.ControlHover
			}
			box = ui.Row(c.Key(spec.BoxKey)).
				Bind(&k.boxHandle).
				FillWidth().Height(34).Radius(4).
				Padding(0, 7, 0, 12).Gap(4).AlignItems(ui.Center).Shrink(0).
				Background(bg)
			applyWin11ControlBorder(box, pal, focused, hasErr)
		}

		box.Children(func() {
			inp := ui.TextInputBase(c.Key(fmt.Sprintf("%s-%d", spec.InputKeyPrefix, k.session)), &k.Draft).
				Bind(&k.inputHandle).
				Grow(1).MinWidth(0).
				Font(pal.MonoFamily).FontSize(12.5).FontWeight(400).
				TextColor(pal.InkPrimary).
				Placeholder(placeholder).
				PlaceholderColor(pal.InkMuted).
				Disabled(verifying).
				Label(spec.InputLabel)
			if k.pendingFocus {
				inp.Focus()
				k.pendingFocus = false
			}
			if !k.Visible {
				inp.Password()
			}
			if inp.Changed() {
				k.Mode = KeyEditorEditing
				k.VerifyError = ""
			}
			if inp.Submitted() {
				if (k.Mode == KeyEditorEditing || k.Mode == KeyEditorRevealed) && !verifying {
					k.submit(spec, false)
				}
			}

			inlineBtnRad := float32(4)
			if pal.IsMac {
				inlineBtnRad = 11
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).KeepFocus().Children(func() {
				if focused && spec.HasSavedKey && !dirty && !verifying {
					clr := ui.ButtonBase(c.Key(spec.ClearKey)).
						KeepFocus().
						Size(22, 22).Radius(inlineBtnRad).Center().
						Cursor(ui.CursorPointer).Label(spec.ClearLabel).Tooltip("清除密钥")
					ink := pal.InkMuted
					if clr.Hovered() {
						ink = pal.InkPrimary
					}
					clr.Children(func() {
						ui.Icon(c, icons.Close).Size(10, 10).TextColor(ink)
					})
					if clr.Clicked() && spec.OnClear != nil {
						spec.OnClear()
					}
				}

				switch {
				case verifying:
					ui.Box(c).Size(22, 22).Center().Children(func() {
						drawSizedSpinner(c, spec.SpinnerKey, 13.5, pal.InkMuted)
					})
				case k.JustSaved:
					ui.Box(c).Size(22, 22).Center().Children(func() {
						ui.Icon(c, icons.Check).Size(13, 13).TextColor(pal.InkSecondary)
					})
				default:
					eyeLabel := "显示密钥"
					eyeSVG := icons.Eye
					if k.Visible {
						eyeLabel = "隐藏密钥"
						eyeSVG = icons.EyeOff
					}
					eye := ui.ButtonBase(c.Key(spec.EyeKey)).
						KeepFocus().
						Size(22, 22).Radius(inlineBtnRad).Center().
						Cursor(ui.CursorPointer).Label(eyeLabel).Tooltip(eyeLabel)
					ink := pal.InkMuted
					if eye.Hovered() {
						ink = pal.InkPrimary
					}
					eye.Children(func() {
						ui.Icon(c, eyeSVG).Size(13.5, 13.5).TextColor(ink)
					})
					if eye.Clicked() {
						k.toggleEye(spec)
					}
				}
			})
		})

		if box.FocusLeft() && !verifying {
			if k.Mode == KeyEditorEditing && k.VerifyError == "" {
				k.submit(spec, false)
			} else if hasRevealed {
				k.Reset()
			}
		}

		// Line 3: inline verify error + force-save escape hatch.
		if k.VerifyError != "" {
			ui.Row(c).Padding(2, 0, 0, 0).Gap(8).AlignItems(ui.Start).FillWidth().Children(func() {
				ui.Text(c, k.VerifyError).FontSize(11.5).TextColor(pal.StatusErr).Grow(1).MinWidth(0).MaxLines(3)
				forceBtn := ui.ButtonBase(c.Key(spec.ForceSaveKey)).KeepFocus().Cursor(ui.CursorPointer).Shrink(0).Label("仍要保存")
				forceBtn.Children(func() {
					ui.Text(c, "仍要保存").FontSize(11.5).TextColor(pal.StatusErr).Underline().SingleLine()
				})
				if forceBtn.Clicked() && spec.OnCommit != nil {
					spec.OnCommit(strings.TrimSpace(k.Draft), true)
				}
			})
		}
	})
}

func (k *KeyEditor) submit(spec keyEditorSpec, skipVerify bool) {
	trimmed := strings.TrimSpace(k.Draft)
	if trimmed == "" {
		if spec.HasSavedKey && k.RevealedSaved != "" && spec.OnClear != nil {
			spec.OnClear()
		} else {
			k.Reset()
		}
		return
	}
	if k.RevealedSaved != "" && trimmed == k.RevealedSaved {
		k.Reset()
		k.VerifyError = ""
		return
	}
	if spec.OnCommit != nil {
		spec.OnCommit(trimmed, skipVerify)
	}
}

func (k *KeyEditor) toggleEye(spec keyEditorSpec) {
	if k.Mode == KeyEditorEditing {
		k.Visible = !k.Visible
		return
	}
	if spec.HasSavedKey {
		if k.Visible && k.Mode == KeyEditorRevealed {
			k.Reset()
		} else if spec.OnReveal != nil {
			if plain := spec.OnReveal(); plain != "" {
				k.Mode = KeyEditorRevealed
				k.RevealedSaved = plain
				k.Draft = plain
				k.Visible = true
				k.session++
				k.pendingFocus = true
			}
		}
		return
	}
	k.Visible = !k.Visible
}
