package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestEncodeWAVHeaderAndPayload(t *testing.T) {
	pcm := make([]byte, 3200)
	binary.LittleEndian.PutUint16(pcm[0:2], uint16(1234))
	wav := EncodeWAV(pcm, 16000)

	if len(wav) != 44+len(pcm) {
		t.Fatalf("len(wav) = %d, want %d", len(wav), 44+len(pcm))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("invalid WAV header markers: %q", string(wav[0:16]))
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != 16000 {
		t.Fatalf("sampleRate = %d, want 16000", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != 3200 {
		t.Fatalf("dataLen = %d, want 3200", got)
	}
	if got := binary.LittleEndian.Uint16(wav[44:46]); got != 1234 {
		t.Fatalf("payload mismatch: got %d, want 1234", got)
	}
}

func TestComputeRMSBounds(t *testing.T) {
	if got := ComputeRMS(nil); got != 0 {
		t.Fatalf("empty RMS = %f, want 0", got)
	}
	silence := make([]byte, 3200)
	if got := ComputeRMS(silence); got != 0 {
		t.Fatalf("silence RMS = %f, want 0", got)
	}

	// Normal desktop speech amplitude (~-30 dBFS) should produce a clearly visible level (> 0.45).
	speech := make([]byte, 3200)
	for i := 0; i < len(speech); i += 2 {
		v := int16(1400 * math.Sin(float64(i)*0.1))
		binary.LittleEndian.PutUint16(speech[i:i+2], uint16(v))
	}
	if sr := ComputeRMS(speech); sr < 0.45 || sr > 0.90 {
		t.Fatalf("normal speech RMS = %f, want in [0.45, 0.90]", sr)
	}

	loud := make([]byte, 3200)
	for i := 0; i < len(loud); i += 2 {
		v := int16(16000 * math.Sin(float64(i)*0.1))
		binary.LittleEndian.PutUint16(loud[i:i+2], uint16(v))
	}
	rms := ComputeRMS(loud)
	if rms < 0.95 || rms > 1.0 {
		t.Fatalf("loud sine RMS = %f, want in [0.95, 1.0]", rms)
	}
}

func TestFeedbackTonesAreValidWAV(t *testing.T) {
	for name, wav := range map[string][]byte{
		"start": StartToneWAV(),
		"end":   EndToneWAV(),
	} {
		if len(wav) <= 44 {
			t.Fatalf("%s tone too short: %d", name, len(wav))
		}
		if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
			t.Fatalf("%s tone missing RIFF/WAVE header", name)
		}
		if sr := binary.LittleEndian.Uint32(wav[24:28]); sr != 48000 {
			t.Fatalf("%s tone sampleRate = %d, want 48000", name, sr)
		}
		// Verify waveform has no phase-jump clicks or pops between adjacent samples.
		pcm := wav[44:]
		var prev int16
		var maxDelta int32
		for i := 0; i+1 < len(pcm); i += 2 {
			cur := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
			if i > 0 {
				d := int32(cur) - int32(prev)
				if d < 0 {
					d = -d
				}
				if d > maxDelta {
					maxDelta = d
				}
			}
			prev = cur
		}
		if maxDelta > 3600 {
			t.Fatalf("%s tone has abrupt sample discontinuity: maxDelta=%d", name, maxDelta)
		}
	}
}

func TestChimePlayerVolumeCompensation(t *testing.T) {
	// Normal or unavailable/muted system volume uses the baseline gain.
	for _, tc := range []struct {
		vol   float64
		muted bool
		ok    bool
		want  float64
	}{
		{0.50, false, true, chimeNormalPlayerVolume},
		{0.30, false, true, chimeNormalPlayerVolume},
		{0.00, false, true, chimeNormalPlayerVolume},
		{0.10, true, true, chimeNormalPlayerVolume},
		{0.10, false, false, chimeNormalPlayerVolume},
	} {
		if got := chimePlayerVolume(tc.vol, tc.muted, tc.ok); math.Abs(got-tc.want) > 1e-6 {
			t.Fatalf("chimePlayerVolume(%v,%v,%v) = %v, want %v", tc.vol, tc.muted, tc.ok, got, tc.want)
		}
	}

	// Below 30% system volume boosts smoothly to match 30% equivalent, capped at 1.0 (no clipping).
	if got := chimePlayerVolume(0.20, false, true); math.Abs(got-chimeNormalPlayerVolume*1.5) > 1e-6 {
		t.Fatalf("chimePlayerVolume(0.20) = %v, want %v", got, chimeNormalPlayerVolume*1.5)
	}
	if got := chimePlayerVolume(0.15, false, true); math.Abs(got-chimeNormalPlayerVolume*2.0) > 1e-6 {
		t.Fatalf("chimePlayerVolume(0.15) = %v, want %v", got, chimeNormalPlayerVolume*2.0)
	}
	if got := chimePlayerVolume(0.05, false, true); got != 1.0 {
		t.Fatalf("chimePlayerVolume(0.05) = %v, want capped 1.0", got)
	}
}

func TestListInputDevicesAlwaysIncludesDefault(t *testing.T) {
	devs := ListInputDevices()
	if len(devs) == 0 || !devs[0].IsDefault || devs[0].ID != "" {
		t.Fatalf("expected default input device first, got %+v", devs)
	}
}
