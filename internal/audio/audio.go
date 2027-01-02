package audio

import (
	"encoding/binary"
	"math"
	"sync"

	mygoaudio "github.com/egoist/mygo/audio"
)

const (
	SampleRate    = 16000
	Channels      = 1
	BitsPerSample = 16
	ChunkDuration = 40 // milliseconds per capture chunk for fast pre-roll & crisp waveform
	ChunkBytes    = SampleRate * Channels * (BitsPerSample / 8) * ChunkDuration / 1000
)

// Device describes an available microphone input device.
type Device struct {
	ID        string
	Name      string
	IsDefault bool
}

// Session represents an active microphone recording stream.
type Session interface {
	Stop() error
}

// ChunkHandler receives 16kHz 16-bit signed LE mono PCM bytes and a normalized RMS level in [0, 1].
type ChunkHandler func(pcm []byte, rms float32)

// EncodeWAV wraps raw 16-bit signed little-endian mono PCM bytes in a standard 44-byte RIFF/WAVE header.
func EncodeWAV(pcm []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = SampleRate
	}
	const (
		numChannels   = 1
		bitsPerSample = 16
	)
	byteRate := uint32(sampleRate * numChannels * (bitsPerSample / 8))
	blockAlign := uint16(numChannels * (bitsPerSample / 8))
	dataLen := uint32(len(pcm))

	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(out[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(out[22:24], numChannels)
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], bitsPerSample)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], pcm)
	return out
}

// ComputeRMS calculates a perceptually scaled loudness level in [0, 1] from 16-bit LE PCM samples
// using logarithmic dBFS mapping so normal desktop microphone speech (-46..-14 dBFS) produces a
// clear, responsive dynamic range while ambient silence stays near 0.
func ComputeRMS(pcm []byte) float32 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sumSq float64
	for i := 0; i < n*2; i += 2 {
		s := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		f := float64(s) / 32768.0
		sumSq += f * f
	}
	rms := math.Sqrt(sumSq / float64(n))
	if rms <= 1e-6 {
		return 0
	}
	const (
		minDB = -50.0
		maxDB = -14.0
	)
	db := 20.0 * math.Log10(rms)
	norm := (db - minDB) / (maxDB - minDB)
	if norm <= 0 {
		return 0
	}
	if norm >= 1 {
		return 1
	}
	return float32(norm)
}

// SynthesizeDewdropWAV generates a single clean, phase-continuous dewdrop chime
// WAV at 48 kHz (native WASAPI/CoreAudio rate) with smooth cosine attack/release
// and a soft decaying 2nd harmonic.
func SynthesizeDewdropWAV(freq float64, durMs int, tau, harmRatio, gain float64) []byte {
	const (
		sr         = 48000
		tailPadMs  = 12
		attackSec  = 0.004
		releaseSec = 0.015
	)
	if durMs <= 0 {
		durMs = 78
	}
	if freq <= 0 {
		freq = 523.25
	}
	if tau <= 0 {
		tau = 0.026
	}
	activeSamples := sr * durMs / 1000
	totalSamples := activeSamples + sr*tailPadMs/1000
	pcm := make([]byte, totalSamples*2)

	activeSec := float64(durMs) / 1000.0
	for i := 0; i < activeSamples; i++ {
		t := float64(i) / float64(sr)
		att := 1.0
		if t < attackSec {
			att = 0.5 * (1.0 - math.Cos(math.Pi*t/attackSec))
		}
		fund := math.Sin(2.0*math.Pi*freq*t) * math.Exp(-t/tau)
		harm := harmRatio * math.Sin(2.0*math.Pi*freq*2.0*t) * math.Exp(-t/(tau*0.35))
		rel := 1.0
		if rem := activeSec - t; rem < releaseSec {
			if rem <= 0 {
				rel = 0
			} else {
				rel = 0.5 * (1.0 - math.Cos(math.Pi*rem/releaseSec))
			}
		}
		sample := att * (fund + harm) * rel * gain
		if sample > 0.95 {
			sample = 0.95
		} else if sample < -0.95 {
			sample = -0.95
		}
		val := int16(sample * 32767)
		binary.LittleEndian.PutUint16(pcm[i*2:i*2+2], uint16(val))
	}
	return EncodeWAV(pcm, sr)
}

var (
	tonesOnce      sync.Once
	startTone      []byte
	endTone        []byte
	startSoundOnce sync.Once
	startSound     *mygoaudio.Sound
	endSound       *mygoaudio.Sound
)

const (
	chimeFloorSystemVolume  = 0.30 // boost internal chime gain when OS volume is below 30%
	chimeNormalPlayerVolume = 0.48 // keeps normal OS volume (>=30%) at exact 0.44 / 0.38 dewdrop gain
)

// chimePlayerVolume returns the [0, 1] player gain for a full-headroom chime
// so that when the OS master volume is unmuted and below 30%, the chime boosts
// up to full clean digital scale to approximate a 30% minimum audible floor.
func chimePlayerVolume(sysVol float64, muted bool, ok bool) float64 {
	if !ok || muted || sysVol <= 0 || sysVol >= chimeFloorSystemVolume {
		return chimeNormalPlayerVolume
	}
	boosted := chimeNormalPlayerVolume * (chimeFloorSystemVolume / sysVol)
	if boosted > 1.0 {
		return 1.0
	}
	return boosted
}

func initTones() {
	tonesOnce.Do(func() {
		// Synthesize full-headroom crisp F5 / C5 dewdrops (scaled by chimePlayerVolume at playback).
		startTone = SynthesizeDewdropWAV(698.46, 78, 0.026, 0.12, 0.92)
		endTone = SynthesizeDewdropWAV(523.25, 70, 0.024, 0.10, 0.80)
	})
}

func initDecodedSounds() {
	startSoundOnce.Do(func() {
		initTones()
		mygoaudio.SetLatency(mygoaudio.LatencyInteractive)
		if s, err := mygoaudio.DecodeSound(startTone); err == nil {
			startSound = s
		}
		if s, err := mygoaudio.DecodeSound(endTone); err == nil {
			endSound = s
		}
	})
}

// StartToneWAV returns the cached gentle recording-start feedback WAV.
func StartToneWAV() []byte {
	initTones()
	return startTone
}

// EndToneWAV returns the cached gentle recording-stop feedback WAV.
func EndToneWAV() []byte {
	initTones()
	return endTone
}

// WarmupTones pre-decodes feedback chimes into memory so the first playback has zero decode delay.
func WarmupTones() {
	initDecodedSounds()
	_, _, _ = systemOutputVolume()
}

func playChime(s *mygoaudio.Sound) {
	if s == nil {
		return
	}
	sysVol, muted, ok := systemOutputVolume()
	p := s.NewPlayer()
	p.SetVolume(chimePlayerVolume(sysVol, muted, ok))
	p.Play()
}

// PlayStartTone plays the recording-start cue via native WASAPI/CoreAudio output.
func PlayStartTone() {
	initDecodedSounds()
	playChime(startSound)
}

// PlayEndTone plays the recording-end cue via native WASAPI/CoreAudio output.
func PlayEndTone() {
	initDecodedSounds()
	playChime(endSound)
}
