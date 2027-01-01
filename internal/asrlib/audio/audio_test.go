package audio

import (
	"bytes"
	"math"
	"testing"

	"github.com/11ximi/lite-ime/internal/asrlib/format"
)

func TestWAVRoundTripAndFbank(t *testing.T) {
	sr := 16000
	n := sr // 1.0 second 440Hz sine wave
	samples := make([]float32, n)
	for i := 0; i < n; i++ {
		samples[i] = float32(0.5 * math.Sin(2.0*math.Pi*440.0*float64(i)/float64(sr)))
	}

	var buf bytes.Buffer
	if err := WriteWAV16(&buf, sr, samples); err != nil {
		t.Fatalf("WriteWAV16: %v", err)
	}
	wav, err := DecodeWAV(buf.Bytes())
	if err != nil {
		t.Fatalf("DecodeWAV: %v", err)
	}
	if wav.SampleRate != sr || len(wav.Samples) != n {
		t.Fatalf("unexpected wav: sr=%d len=%d", wav.SampleRate, len(wav.Samples))
	}

	ext, err := NewFbankExtractor(format.DefaultFeatureConfig())
	if err != nil {
		t.Fatalf("NewFbankExtractor: %v", err)
	}
	feats, frames := ext.Extract(wav.Samples)
	// (16000 - 400) / 160 + 1 = 98 frames
	if frames != 98 {
		t.Fatalf("got %d frames, want 98", frames)
	}
	if len(feats) != frames*80 {
		t.Fatalf("unexpected feat len %d", len(feats))
	}
	// Verify CMVN produced ~0 mean on middle bin
	var mean float64
	for f := 0; f < frames; f++ {
		mean += float64(feats[f*80+10])
	}
	mean /= float64(frames)
	if math.Abs(mean) > 1e-4 {
		t.Fatalf("expected ~0 CMVN mean, got %f", mean)
	}
}

func TestVADDetectsSpeechBurst(t *testing.T) {
	sr := 16000
	pcm := make([]float32, sr*2) // 2s total
	// Speech burst from 0.5s to 1.2s
	for i := sr / 2; i < sr*12/10; i++ {
		pcm[i] = float32(0.3 * math.Sin(2.0*math.Pi*300.0*float64(i)/float64(sr)))
	}
	segs := DetectSpeech(pcm, DefaultVADConfig())
	if len(segs) != 1 {
		t.Fatalf("expected 1 speech segment, got %d (%+v)", len(segs), segs)
	}
	if segs[0].Start > sr/2 || segs[0].End < sr*12/10 {
		t.Fatalf("segment bounds %+v missed speech burst", segs[0])
	}
}
