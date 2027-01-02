package main

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"reword/internal/asr"
	"reword/internal/audio"
	"reword/internal/llm"
	"reword/internal/osbridge"
	"reword/internal/providers"
	"reword/internal/store"
	"reword/internal/uiapp"
)

const (
	voiceMinDurationBytes      = audio.SampleRate * 2 / 4  // 250ms minimum speech duration
	voiceMaxRecordSeconds      = 60                        // single-utterance cap (safe under Volcengine 90s / DeepSeek 120s)
	voiceCountdownStartSeconds = 10                        // show HUD countdown only during the final 10s
	voiceMaxPCMBytes           = audio.SampleRate * 2 * 65 // hard memory cap (60s + pre-roll/tail buffer)
	voicePreRollMaxBytes       = audio.SampleRate * 2 * 2  // cap silent pre-roll at 2s
	voiceTailPadDuration       = 80 * time.Millisecond     // capture trailing syllable on key release
	voiceSilencePeakRMS        = 0.08
	voiceRetryTTL              = 10 * time.Minute
)

func voiceRecordingCountdown(elapsed time.Duration) (remainingSec int, expired bool) {
	maxDur := time.Duration(voiceMaxRecordSeconds) * time.Second
	if elapsed >= maxDur {
		return 0, true
	}
	remaining := maxDur - elapsed
	if remaining > time.Duration(voiceCountdownStartSeconds)*time.Second {
		return 0, false
	}
	sec := int(math.Ceil(remaining.Seconds()))
	if sec < 1 {
		sec = 1
	}
	if sec > voiceCountdownStartSeconds {
		sec = voiceCountdownStartSeconds
	}
	return sec, false
}

// voicePreRoll opens the microphone the instant the voice key goes down (t=0ms)
// so speech spoken during the hold-confirmation window is never clipped.
// If the press turns out to be a quick tap or combo (OnDisarm), the capture is
// silently closed and discarded; if promoted (OnStart), the exact same open
// audio stream hands off seamlessly to activeVoiceSession with zero gap.
type voicePreRoll struct {
	mu       sync.Mutex
	ready    chan struct{}
	sess     audio.Session
	startErr error
	target   *osbridge.TargetWindow
	chunks   [][]byte
	bufBytes int
	peakRMS  float32
	sink     func(pcm []byte, rms float32)
	discard  bool
}

func (p *voicePreRoll) onChunk(pcm []byte, rms float32) {
	p.mu.Lock()
	if p.discard {
		p.mu.Unlock()
		return
	}
	if p.sink != nil {
		sink := p.sink
		p.mu.Unlock()
		sink(pcm, rms)
		return
	}
	if p.bufBytes+len(pcm) <= voicePreRollMaxBytes {
		cp := append([]byte(nil), pcm...)
		p.chunks = append(p.chunks, cp)
		p.bufBytes += len(cp)
	}
	if rms > p.peakRMS {
		p.peakRMS = rms
	}
	p.mu.Unlock()
}

func (p *voicePreRoll) stopAndDiscard() {
	p.mu.Lock()
	if p.discard {
		p.mu.Unlock()
		return
	}
	p.discard = true
	p.chunks = nil
	p.sink = nil
	p.mu.Unlock()

	<-p.ready
	p.mu.Lock()
	s := p.sess
	p.sess = nil
	p.mu.Unlock()
	if s != nil {
		_ = s.Stop()
	}
}

// attachSink promotes the pre-roll capture into an active recording session without
// closing or reopening the microphone, returning the open audio.Session plus any
// PCM chunks already buffered since KeyDown.
func (p *voicePreRoll) attachSink(sink func(pcm []byte, rms float32)) (audio.Session, [][]byte, float32, error) {
	<-p.ready
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.discard {
		return nil, nil, 0, errors.New("pre-roll discarded")
	}
	if p.startErr != nil || p.sess == nil {
		return nil, nil, 0, p.startErr
	}
	p.sink = sink
	buffered := p.chunks
	p.chunks = nil
	peak := p.peakRMS
	s := p.sess
	p.sess = nil
	return s, buffered, peak, nil
}

type lastFailedVoice struct {
	target          *osbridge.TargetWindow
	editableAtStart bool
	pcm             []byte
	transcript      string
	screenCtx       string
	expiresAt       time.Time
}

type activeVoiceSession struct {
	flowID       uint64
	target       *osbridge.TargetWindow
	editableDone chan bool
	anchor       *hudAnchor
	startedAt    time.Time
	soundOn      bool

	ctx    context.Context
	cancel context.CancelFunc

	mu            sync.Mutex
	audioSess     audio.Session
	asrSess       asr.Session
	asrInitErr    error
	asrReady      chan struct{}
	pendingChunks [][]byte
	pcm           bytes.Buffer
	latestRMS     float32
	windowPeakRMS float32
	peakRMS       float32
	finished      bool

	ocrDone    chan string
	tickerStop chan struct{}
}

func (a *rewordApp) showVoiceSettingsWindow() {
	if a.settingsWin == nil || a.settingsCtrl == nil {
		return
	}
	mygo.RunOnMain(func() {
		if !a.preview.enabled {
			a.refreshSystemStatusInSettings()
			a.settingsCtrl.InputDevices = audio.ListInputDevices()
		}
		a.settingsCtrl.Settings = a.st.GetSettings()
		a.settingsCtrl.OpenVoice(true)
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()
	})
}

// ==================== Settings Live Microphone Level Monitor ====================

func (a *rewordApp) startMicMonitor() {
	a.mu.Lock()
	if a.micMonitorActive || a.activeVoice != nil || a.quitting.Load() {
		a.mu.Unlock()
		return
	}
	a.micMonitorActive = true
	devID := a.st.GetSettings().Voice.InputDeviceID
	a.mu.Unlock()

	var lastUpdate time.Time
	sess, err := audio.StartCapture(devID, func(_ []byte, rms float32) {
		now := time.Now()
		if now.Sub(lastUpdate) < 55*time.Millisecond {
			return
		}
		lastUpdate = now
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if a.settingsCtrl != nil && a.settingsCtrl.Page == uiapp.PageVoice {
					a.settingsCtrl.MicLevel = rms
					a.settingsCtrl.MicError = ""
				}
			})
		}
	})
	if err != nil {
		a.mu.Lock()
		a.micMonitorActive = false
		a.mu.Unlock()
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if a.settingsCtrl != nil {
					a.settingsCtrl.MicLevel = 0
					a.settingsCtrl.MicError = err.Error()
				}
			})
		}
		return
	}

	a.mu.Lock()
	if !a.micMonitorActive || a.activeVoice != nil || a.quitting.Load() {
		a.mu.Unlock()
		_ = sess.Stop()
		return
	}
	a.micMonitor = sess
	a.mu.Unlock()
}

func (a *rewordApp) stopMicMonitor() {
	a.mu.Lock()
	sess := a.micMonitor
	a.micMonitor = nil
	a.micMonitorActive = false
	a.mu.Unlock()

	if sess != nil {
		_ = sess.Stop()
	}
	if a.settingsWin != nil && !a.quitting.Load() {
		a.settingsWin.Update(func() {
			if a.settingsCtrl != nil {
				a.settingsCtrl.MicLevel = 0
				a.settingsCtrl.MicError = ""
			}
		})
	}
}

func (a *rewordApp) restartMicMonitor() {
	a.stopMicMonitor()
	a.startMicMonitor()
}

// ==================== Voice Settings Key Verification & Notices ====================

func (a *rewordApp) commitVolcKeyAsync(rawKey string, skipVerify bool) {
	gen, ctx := a.volcKeyFlow.begin()
	a.volcKeyFlow.clearNotice(&a.settingsCtrl.VolcKey)
	a.volcKeyFlow.clearSavedFlash(&a.settingsCtrl.VolcKey)
	a.settingsCtrl.VolcKey.BeginVerify()
	a.settingsWin.Invalidate()

	resID := a.st.GetSettings().Voice.VolcResourceID
	go func() {
		if !skipVerify {
			err := asr.TestConnection(ctx, asr.Config{
				ProviderID:     asr.ProviderVolcengine,
				APIKey:         rawKey,
				VolcResourceID: resID,
			})
			if !a.volcKeyFlow.isCurrent(gen) {
				return
			}
			if err != nil {
				if a.settingsWin != nil {
					a.settingsWin.Update(func() {
						if !a.volcKeyFlow.isCurrent(gen) {
							return
						}
						a.settingsCtrl.VolcKey.FailVerify(err.Error())
					})
				}
				return
			}
		}

		if !a.volcKeyFlow.isCurrent(gen) {
			return
		}
		updated, err := a.st.SaveVolcAPIKey(rawKey)
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if !a.volcKeyFlow.isCurrent(gen) {
					return
				}
				if err != nil {
					a.settingsCtrl.VolcKey.FailVerify(formatSecretError(err))
					return
				}
				a.settingsCtrl.Settings = updated
				a.settingsCtrl.ResetVolcKeyEditor()
				a.settingsCtrl.VolcKey.VerifyError = ""
				a.volcKeyFlow.flashSaved(a.settingsWin, &a.settingsCtrl.VolcKey)
				a.volcKeyFlow.showNotice(a.settingsWin, &a.settingsCtrl.VolcKey, "已保存", false, false, 2400*time.Millisecond)
			})
		}
	}()
}

func (a *rewordApp) testDeepSeekASRAsync() {
	key := a.st.GetAPIKey(providers.ProviderDeepSeek)
	if strings.TrimSpace(key) == "" {
		a.settingsCtrl.DeepSeekASRStatus = "请先在润色模型中配置 DeepSeek 密钥"
		a.settingsCtrl.DeepSeekASRError = true
		a.settingsWin.Invalidate()
		return
	}
	a.settingsCtrl.DeepSeekASRTesting = true
	a.settingsCtrl.DeepSeekASRStatus = ""
	a.settingsCtrl.DeepSeekASRError = false
	a.settingsWin.Invalidate()

	go func() {
		err := asr.TestConnection(context.Background(), asr.Config{
			ProviderID: asr.ProviderDeepSeek,
			APIKey:     key,
		})
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				a.settingsCtrl.DeepSeekASRTesting = false
				if err != nil {
					a.settingsCtrl.DeepSeekASRStatus = err.Error()
					a.settingsCtrl.DeepSeekASRError = true
				} else {
					a.settingsCtrl.DeepSeekASRStatus = "DeepSeek 语音识别连接正常"
					a.settingsCtrl.DeepSeekASRError = false
				}
			})
		}
	}()
}

// ==================== Push-to-Talk Voice Recording & Processing ====================

func (a *rewordApp) buildASRConfig(cfg store.Settings) asr.Config {
	switch cfg.Voice.ProviderID {
	case asr.ProviderVolcengine:
		return asr.Config{
			ProviderID:     asr.ProviderVolcengine,
			APIKey:         a.st.GetVolcAPIKey(),
			VolcResourceID: cfg.Voice.VolcResourceID,
		}
	default:
		return asr.Config{
			ProviderID: asr.ProviderDeepSeek,
			APIKey:     a.st.GetAPIKey(providers.ProviderDeepSeek),
		}
	}
}

func (a *rewordApp) classifyVoiceErrorAction(msg string, provider asr.ProviderID) uiapp.HudAction {
	if classifyErrorAction(msg) == uiapp.HudActionSettings ||
		strings.Contains(msg, "语音密钥") ||
		strings.Contains(msg, "火山引擎密钥") ||
		strings.Contains(msg, "语音 API Key") ||
		strings.Contains(msg, "火山引擎 API Key") ||
		strings.Contains(msg, "开通对应模型") ||
		strings.Contains(msg, "语音配置") {
		if provider == asr.ProviderVolcengine && strings.Contains(msg, "火山") {
			return uiapp.HudActionVoiceSettings
		}
		return uiapp.HudActionSettings
	}
	return uiapp.HudActionRetry
}

func (a *rewordApp) onVoiceHoldArm() {
	if a.bridge == nil || a.quitting.Load() {
		return
	}

	a.mu.Lock()
	if a.flowKind != flowIdle || a.activeVoice != nil {
		a.mu.Unlock()
		return
	}
	prevPre := a.voicePreRoll
	// Allow arming even when no external input window is focused (clipboard-only mode).
	target := a.bridge.CaptureActiveTarget()
	pr := &voicePreRoll{
		ready:  make(chan struct{}),
		target: target,
	}
	a.voicePreRoll = pr
	a.mu.Unlock()

	if prevPre != nil {
		go prevPre.stopAndDiscard()
	}

	a.stopMicMonitor()
	devID := a.st.GetSettings().Voice.InputDeviceID

	sess, err := audio.StartCapture(devID, pr.onChunk)
	pr.mu.Lock()
	pr.sess = sess
	pr.startErr = err
	discarded := pr.discard
	if discarded {
		pr.sess = nil
	}
	pr.mu.Unlock()
	close(pr.ready)

	if discarded && sess != nil {
		_ = sess.Stop()
	}
}

func (a *rewordApp) onVoiceHoldDisarm() {
	a.mu.Lock()
	pr := a.voicePreRoll
	a.voicePreRoll = nil
	a.mu.Unlock()
	if pr != nil {
		pr.stopAndDiscard()
	}
}

func (a *rewordApp) onVoiceHoldStart() {
	if a.bridge == nil || a.quitting.Load() {
		return
	}

	a.mu.Lock()
	if a.flowKind != flowIdle || a.activeVoice != nil {
		pr := a.voicePreRoll
		a.voicePreRoll = nil
		a.mu.Unlock()
		if pr != nil {
			go pr.stopAndDiscard()
		}
		return
	}
	pr := a.voicePreRoll
	a.voicePreRoll = nil

	var target *osbridge.TargetWindow
	if pr != nil && pr.target != nil {
		target = pr.target
	} else {
		target = a.bridge.CaptureActiveTarget()
	}
	a.flowKind = flowVoice
	a.activeFlowID++
	flowID := a.activeFlowID
	a.mu.Unlock()

	anchor := anchorFromTarget(target)
	cfg := a.st.GetSettings()

	// Validate ASR and LLM prerequisites upfront.
	if cfg.Voice.ProviderID == asr.ProviderVolcengine && !cfg.Voice.HasVolcAPIKey {
		if pr != nil {
			go pr.stopAndDiscard()
		}
		a.releaseFlow(flowID)
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: "请先配置火山密钥",
			Action:  uiapp.HudActionVoiceSettings,
		}, anchor, 4800*time.Millisecond)
		return
	}
	if cfg.Voice.ProviderID == asr.ProviderDeepSeek && !cfg.Voice.HasDeepSeekKey {
		if pr != nil {
			go pr.stopAndDiscard()
		}
		a.releaseFlow(flowID)
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: "请先配置 DeepSeek 密钥",
			Action:  uiapp.HudActionSettings,
		}, anchor, 4800*time.Millisecond)
		return
	}
	llmSpec := providers.Get(cfg.API.ProviderID)
	if (llmSpec.RequiresKey && !cfg.API.HasAPIKey) || strings.TrimSpace(cfg.API.Model) == "" {
		if pr != nil {
			go pr.stopAndDiscard()
		}
		a.releaseFlow(flowID)
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: "请先配置润色模型",
			Action:  uiapp.HudActionSettings,
		}, anchor, 4800*time.Millisecond)
		return
	}

	// Ensure Settings mic monitor is closed before recording.
	a.stopMicMonitor()

	voiceCtx, voiceCancel := context.WithCancel(context.Background())
	sess := &activeVoiceSession{
		flowID:       flowID,
		target:       target,
		editableDone: make(chan bool, 1),
		anchor:       anchor,
		startedAt:    time.Now(),
		soundOn:      cfg.Voice.SoundFeedback,
		ctx:          voiceCtx,
		cancel:       voiceCancel,
		asrReady:     make(chan struct{}),
		ocrDone:      make(chan string, 1),
		tickerStop:   make(chan struct{}),
	}

	a.mu.Lock()
	if !a.isFlowCurrentLocked(flowID) {
		a.mu.Unlock()
		if pr != nil {
			go pr.stopAndDiscard()
		}
		voiceCancel()
		return
	}
	a.activeVoice = sess
	a.mu.Unlock()

	// Mute other active apps (music/video/browser) during speech capture so speaker
	// playback never drowns out the microphone; Reword's own chimes stay audible.
	audio.DuckOtherApps()

	if sess.soundOn {
		go audio.PlayStartTone()
	}

	a.showHud(uiapp.HudState{
		Kind:       uiapp.HudRecording,
		AudioLevel: 0,
	}, anchor, 0)

	// Probe editable focus asynchronously so COM UIA / macOS AX adds zero jitter to chime & HUD.
	if target != nil && a.bridge != nil {
		go func() {
			sess.editableDone <- a.bridge.IsEditableFocus(target)
		}()
	} else {
		sess.editableDone <- false
	}

	// Capture screen OCR context in parallel while the user speaks (zero added latency on release).
	if cfg.ScreenContext && a.bridge != nil && target != nil {
		go func() {
			ocrCtx, ocrCancel := context.WithTimeout(voiceCtx, time.Duration(osbridge.DefaultContextTimeout)*time.Millisecond)
			ctxText := a.bridge.CaptureWindowContext(ocrCtx, target, "")
			ocrCancel()
			sess.ocrDone <- ctxText
		}()
	} else {
		sess.ocrDone <- ""
	}

	onVoiceChunk := func(pcm []byte, rms float32) {
		sess.mu.Lock()
		if sess.finished {
			sess.mu.Unlock()
			return
		}
		if remain := voiceMaxPCMBytes - sess.pcm.Len(); remain > 0 {
			if len(pcm) > remain {
				_, _ = sess.pcm.Write(pcm[:remain])
			} else {
				_, _ = sess.pcm.Write(pcm)
			}
		}
		sess.latestRMS = rms
		if rms > sess.windowPeakRMS {
			sess.windowPeakRMS = rms
		}
		if rms > sess.peakRMS {
			sess.peakRMS = rms
		}
		asrS := sess.asrSess
		if asrS == nil && sess.asrInitErr == nil {
			cp := append([]byte(nil), pcm...)
			sess.pendingChunks = append(sess.pendingChunks, cp)
		}
		sess.mu.Unlock()

		if asrS != nil {
			_ = asrS.SendPCM(pcm)
		}
	}

	// Promote pre-roll audio stream seamlessly (preserves every syllable spoken from KeyDown t=0ms)
	// or open capture directly if pre-roll was unavailable.
	var audioSess audio.Session
	var preChunks [][]byte
	var prePeak float32
	var capErr error
	if pr != nil {
		audioSess, preChunks, prePeak, capErr = pr.attachSink(onVoiceChunk)
	}
	if audioSess == nil && capErr == nil {
		audioSess, capErr = audio.StartCapture(cfg.Voice.InputDeviceID, onVoiceChunk)
	}
	if capErr != nil {
		a.abortActiveVoice()
		a.releaseFlow(flowID)
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: shortenHudError(capErr.Error()),
			Action:  uiapp.HudActionVoiceSettings,
		}, anchor, 4800*time.Millisecond)
		return
	}

	// Prepend buffered pre-roll PCM chunks before any chunks captured after sink attachment.
	sess.mu.Lock()
	if sess.finished {
		sess.mu.Unlock()
		_ = audioSess.Stop()
		return
	}
	sess.audioSess = audioSess
	if len(preChunks) > 0 {
		var merged bytes.Buffer
		for _, c := range preChunks {
			_, _ = merged.Write(c)
		}
		_, _ = merged.Write(sess.pcm.Bytes())
		sess.pcm = merged
		sess.pendingChunks = append(preChunks, sess.pendingChunks...)
		if prePeak > sess.peakRMS {
			sess.peakRMS = prePeak
		}
		if prePeak > sess.windowPeakRMS {
			sess.windowPeakRMS = prePeak
		}
	}
	sess.mu.Unlock()

	// Initialize ASR session asynchronously; drain all queued chunks strictly in
	// chronological order before publishing sess.asrSess to live audio callbacks.
	asrCfg := a.buildASRConfig(cfg)
	go func() {
		defer close(sess.asrReady)
		s, err := asr.StartSession(voiceCtx, asrCfg)
		if err != nil {
			sess.mu.Lock()
			sess.asrInitErr = err
			sess.mu.Unlock()
			return
		}
		for {
			if voiceCtx.Err() != nil {
				s.Abort()
				return
			}
			sess.mu.Lock()
			if len(sess.pendingChunks) == 0 {
				sess.asrSess = s
				sess.mu.Unlock()
				return
			}
			queued := sess.pendingChunks
			sess.pendingChunks = nil
			sess.mu.Unlock()

			for _, chunk := range queued {
				if voiceCtx.Err() != nil {
					s.Abort()
					return
				}
				if sendErr := s.SendPCM(chunk); sendErr != nil {
					sess.mu.Lock()
					if sess.asrInitErr == nil {
						sess.asrInitErr = sendErr
					}
					sess.mu.Unlock()
					s.Abort()
					return
				}
			}
		}
	}()

	// Drive live HUD waveform with fast-attack / smooth-decay envelope at ~30fps.
	go func() {
		tk := time.NewTicker(33 * time.Millisecond)
		defer tk.Stop()
		var displayLevel float32
		for {
			select {
			case <-sess.tickerStop:
				return
			case <-tk.C:
				remSec, expired := voiceRecordingCountdown(time.Since(sess.startedAt))
				if expired {
					go a.onVoiceHoldEnd()
					return
				}
				sess.mu.Lock()
				peak := sess.windowPeakRMS
				sess.windowPeakRMS = 0
				latest := sess.latestRMS
				done := sess.finished
				sess.mu.Unlock()
				if done {
					return
				}
				target := peak
				if latest > target {
					target = latest
				}
				if target > displayLevel {
					// Fast attack so syllables visibly jump immediately.
					displayLevel += (target - displayLevel) * 0.72
				} else {
					// Smooth decay between syllables.
					displayLevel *= 0.80
					if displayLevel < 0.01 {
						displayLevel = 0
					}
				}
				lvl := displayLevel
				mygo.RunOnMain(func() {
					if a.hudCtrl != nil && a.hudCtrl.State.Kind == uiapp.HudRecording {
						a.hudCtrl.State.AudioLevel = lvl
						a.hudCtrl.State.RemainingSeconds = remSec
						if a.hudWin != nil {
							a.hudWin.Invalidate()
						}
					}
				})
			}
		}
	}()
}

func (a *rewordApp) onVoiceHoldCancel() {
	_ = a.cancelActiveVoice()
}

func (a *rewordApp) cancelActiveVoice() bool {
	a.mu.Lock()
	sess := a.activeVoice
	if sess == nil {
		a.mu.Unlock()
		return false
	}
	a.activeVoice = nil
	a.activeFlowID++
	a.flowKind = flowIdle
	a.mu.Unlock()

	a.teardownVoiceSession(sess, true)
	a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "已取消"}, sess.anchor, 1100*time.Millisecond)
	return true
}

func (a *rewordApp) abortActiveVoice() {
	a.mu.Lock()
	sess := a.activeVoice
	a.activeVoice = nil
	pr := a.voicePreRoll
	a.voicePreRoll = nil
	a.mu.Unlock()
	if pr != nil {
		pr.stopAndDiscard()
	}
	if sess != nil {
		a.teardownVoiceSession(sess, true)
	}
}

func (a *rewordApp) teardownVoiceSession(sess *activeVoiceSession, abortASR bool) {
	sess.mu.Lock()
	already := sess.finished
	sess.finished = true
	audioSess := sess.audioSess
	sess.audioSess = nil
	asrSess := sess.asrSess
	sess.mu.Unlock()

	if !already {
		close(sess.tickerStop)
	}
	if audioSess != nil {
		_ = audioSess.Stop()
	}
	if !already {
		audio.UnduckOtherApps()
	}
	if abortASR {
		sess.cancel()
		if asrSess != nil {
			asrSess.Abort()
		}
	}
}

func (a *rewordApp) onVoiceHoldEnd() {
	a.mu.Lock()
	sess := a.activeVoice
	if sess == nil {
		a.mu.Unlock()
		return
	}
	a.activeVoice = nil
	a.mu.Unlock()

	defer a.releaseFlow(sess.flowID)

	if sess.soundOn {
		go audio.PlayEndTone()
	}

	// Capture a brief 80ms tail after key-up so the user's final syllable is never clipped.
	time.Sleep(voiceTailPadDuration)

	// Stop audio capture cleanly so the final DMA chunk is flushed into sess.pcm & ASR.
	a.teardownVoiceSession(sess, false)
	defer sess.cancel()

	if !a.isFlowCurrent(sess.flowID) {
		return
	}

	sess.mu.Lock()
	pcmCopy := append([]byte(nil), sess.pcm.Bytes()...)
	peakRMS := sess.peakRMS
	sess.mu.Unlock()

	if len(pcmCopy) < voiceMinDurationBytes || peakRMS < voiceSilencePeakRMS {
		<-sess.asrReady
		sess.mu.Lock()
		asrS := sess.asrSess
		sess.mu.Unlock()
		if asrS != nil {
			asrS.Abort()
		}
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "未检测到声音"}, sess.anchor, 1500*time.Millisecond)
		return
	}

	a.showHud(uiapp.HudState{Kind: uiapp.HudPolishing, Message: "识别中"}, sess.anchor, 0)

	// Wait for ASR session initialization to finish before calling Finish.
	<-sess.asrReady
	if !a.isFlowCurrent(sess.flowID) {
		return
	}

	cfg := a.st.GetSettings()
	sess.mu.Lock()
	asrS := sess.asrSess
	initErr := sess.asrInitErr
	sess.mu.Unlock()

	var transcript string
	var asrErr error
	if initErr != nil {
		asrErr = initErr
	} else if asrS == nil {
		asrErr = errors.New("语音识别会话未初始化")
	} else {
		transcript, asrErr = asrS.Finish(sess.ctx)
	}

	if !a.isFlowCurrent(sess.flowID) {
		return
	}

	// Read editable-focus probe & OCR context (both normally finished while speaking).
	var editableAtStart bool
	select {
	case editableAtStart = <-sess.editableDone:
	case <-time.After(180 * time.Millisecond):
	}
	var screenCtx string
	select {
	case screenCtx = <-sess.ocrDone:
	case <-time.After(350 * time.Millisecond):
	}

	if asrErr != nil {
		if errors.Is(asrErr, asr.ErrUserCancelled) {
			return
		}
		if errors.Is(asrErr, asr.ErrEmptySpeech) {
			a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "未识别到有效语音"}, sess.anchor, 1800*time.Millisecond)
			return
		}
		msg := asrErr.Error()
		action := a.classifyVoiceErrorAction(msg, cfg.Voice.ProviderID)
		a.mu.Lock()
		if action == uiapp.HudActionRetry {
			a.lastFailedVoice = &lastFailedVoice{
				target:          sess.target,
				editableAtStart: editableAtStart,
				pcm:             pcmCopy,
				screenCtx:       screenCtx,
				expiresAt:       time.Now().Add(voiceRetryTTL),
			}
			a.lastFailed = nil
		} else {
			a.lastFailedVoice = nil
		}
		a.mu.Unlock()
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: shortenHudError(msg),
			Action:  action,
		}, sess.anchor, 5200*time.Millisecond)
		return
	}

	a.finishVoiceWithTranscript(sess.flowID, sess.target, editableAtStart, pcmCopy, transcript, screenCtx)
}

func (a *rewordApp) retryFailedVoice(flowID uint64, snap lastFailedVoice) {
	anchor := anchorFromTarget(snap.target)
	cfg := a.st.GetSettings()

	transcript := strings.TrimSpace(snap.transcript)
	if transcript == "" {
		a.showHud(uiapp.HudState{Kind: uiapp.HudPolishing, Message: "识别中"}, anchor, 0)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		t, err := asr.TranscribePCM(ctx, a.buildASRConfig(cfg), snap.pcm)
		cancel()
		if !a.isFlowCurrent(flowID) {
			return
		}
		if err != nil {
			if errors.Is(err, asr.ErrUserCancelled) {
				return
			}
			if errors.Is(err, asr.ErrEmptySpeech) {
				a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "未识别到有效语音"}, anchor, 1800*time.Millisecond)
				return
			}
			msg := err.Error()
			action := a.classifyVoiceErrorAction(msg, cfg.Voice.ProviderID)
			a.showHud(uiapp.HudState{
				Kind:    uiapp.HudError,
				Message: shortenHudError(msg),
				Action:  action,
			}, anchor, 5200*time.Millisecond)
			return
		}
		transcript = t
	}

	a.finishVoiceWithTranscript(flowID, snap.target, snap.editableAtStart, snap.pcm, transcript, snap.screenCtx)
}

func (a *rewordApp) finishVoiceWithTranscript(flowID uint64, target *osbridge.TargetWindow, editableAtStart bool, pcm []byte, transcript string, screenCtx string) {
	anchor := anchorFromTarget(target)

	a.showHud(uiapp.HudState{Kind: uiapp.HudPolishing, Message: "整理中"}, anchor, 0)

	targetApp := formatTargetAppContext(target)

	res, err := a.llmSvc.PolishVoiceWithContext(transcript, targetApp, screenCtx)
	a.recordRecentPolish("voice", target, targetApp, transcript, res.Text, res.Model, 0, res.DurationMs, err)
	a.logPolishDebug("voice", target, targetApp, screenCtx, transcript, res.Text, res.Model, 0, res.DurationMs, err)
	if !a.isFlowCurrent(flowID) {
		return
	}
	if err != nil {
		if errors.Is(err, llm.ErrUserCancelled) {
			return
		}
		msg := err.Error()
		action := classifyErrorAction(msg)
		a.mu.Lock()
		if action == uiapp.HudActionRetry {
			a.lastFailedVoice = &lastFailedVoice{
				target:          target,
				editableAtStart: editableAtStart,
				pcm:             pcm,
				transcript:      transcript,
				screenCtx:       screenCtx,
				expiresAt:       time.Now().Add(voiceRetryTTL),
			}
			a.lastFailed = nil
		} else {
			a.lastFailedVoice = nil
		}
		a.mu.Unlock()
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: shortenHudError(msg),
			Action:  action,
		}, anchor, 5200*time.Millisecond)
		return
	}

	a.mu.Lock()
	a.lastFailedVoice = nil
	a.mu.Unlock()

	finalText := strings.TrimSpace(res.Text)
	if finalText == "" {
		finalText = strings.TrimSpace(transcript)
	}
	if finalText == "" {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "未识别到有效语音"}, anchor, 1800*time.Millisecond)
		return
	}

	// If no editable input box was focused when recording started, deliver directly to the clipboard.
	if target == nil || !editableAtStart {
		mygo.Clipboard.WriteText(finalText)
		a.showHud(uiapp.HudState{
			Kind:       uiapp.HudDone,
			CopiedOnly: true,
			Message:    "结果已复制",
		}, anchor, 2200*time.Millisecond)
		return
	}

	if !a.bridge.IsTargetStillForeground(target) {
		mygo.Clipboard.WriteText(finalText)
		a.showHud(uiapp.HudState{
			Kind:       uiapp.HudDone,
			CopiedOnly: true,
			Message:    "已切窗，结果已复制",
		}, anchor, 2600*time.Millisecond)
		return
	}

	replaced := a.bridge.ReplaceInTarget(target, finalText, osbridge.ReplaceOptions{
		SelectAllFirst:   false,
		RestoreClipboard: true,
		Refocus:          false,
	})
	if replaced {
		a.showHud(uiapp.HudState{Kind: uiapp.HudDone}, anchor, 1400*time.Millisecond)
	} else {
		mygo.Clipboard.WriteText(finalText)
		a.showHud(uiapp.HudState{
			Kind:       uiapp.HudDone,
			CopiedOnly: true,
			Message:    "未能写入，结果已复制",
		}, anchor, 2600*time.Millisecond)
	}
}

func (a *rewordApp) releaseFlow(flowID uint64) {
	a.mu.Lock()
	if a.activeFlowID == flowID {
		a.flowKind = flowIdle
	}
	a.mu.Unlock()
}

func (a *rewordApp) isFlowCurrentLocked(flowID uint64) bool {
	return a.activeFlowID == flowID
}
