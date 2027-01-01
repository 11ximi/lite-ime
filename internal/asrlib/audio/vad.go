package audio

import "math"

// Segment represents a voiced time span in sample indices [Start, End).
type Segment struct {
	Start int
	End   int
}

// VADConfig controls lightweight energy-based speech endpointing.
type VADConfig struct {
	SampleRate    int
	FrameMs       int     // analysis window, default 20ms
	EnergyRatio   float64 // speech RMS threshold relative to adaptive noise floor, default 2.5
	MinRMS        float64 // absolute minimum RMS floor, default 0.008
	MinSpeechMs   int     // discard speech bursts shorter than this, default 120ms
	MinSilenceMs  int     // split segment after silence longer than this, default 350ms
	PadMs         int     // pad each segment start/end by this amount, default 120ms
	MaxSegmentSec float64 // force split long continuous speech, default 15.0s
}

func DefaultVADConfig() VADConfig {
	return VADConfig{
		SampleRate:    16000,
		FrameMs:       20,
		EnergyRatio:   2.5,
		MinRMS:        0.008,
		MinSpeechMs:   120,
		MinSilenceMs:  350,
		PadMs:         120,
		MaxSegmentSec: 15.0,
	}
}

// DetectSpeech splits a PCM buffer into active speech segments using adaptive energy thresholding.
func DetectSpeech(samples []float32, cfg VADConfig) []Segment {
	if len(samples) == 0 || cfg.SampleRate <= 0 {
		return nil
	}
	frameSamples := cfg.SampleRate * cfg.FrameMs / 1000
	if frameSamples <= 0 {
		frameSamples = 320
	}
	numFrames := len(samples) / frameSamples
	if numFrames == 0 {
		return []Segment{{Start: 0, End: len(samples)}}
	}

	rms := make([]float64, numFrames)
	minVal := math.MaxFloat64
	for f := 0; f < numFrames; f++ {
		seg := samples[f*frameSamples : (f+1)*frameSamples]
		var sq float64
		for _, s := range seg {
			sq += float64(s) * float64(s)
		}
		v := math.Sqrt(sq / float64(frameSamples))
		rms[f] = v
		if v < minVal {
			minVal = v
		}
	}

	// Estimate noise floor from quietest 20% frames
	noiseFloor := minVal
	if noiseFloor < 1e-4 {
		noiseFloor = 1e-4
	}
	thresh := math.Max(cfg.MinRMS, noiseFloor*cfg.EnergyRatio)

	minSpeechFrames := max(1, cfg.MinSpeechMs/cfg.FrameMs)
	minSilenceFrames := max(1, cfg.MinSilenceMs/cfg.FrameMs)
	padSamples := cfg.SampleRate * cfg.PadMs / 1000
	maxSamples := int(cfg.MaxSegmentSec * float64(cfg.SampleRate))

	var segs []Segment
	inSpeech := false
	segStart := 0
	silCount := 0

	for f := 0; f < numFrames; f++ {
		voiced := rms[f] >= thresh
		if !inSpeech {
			if voiced {
				inSpeech = true
				segStart = f
				silCount = 0
			}
		} else {
			if voiced {
				silCount = 0
			} else {
				silCount++
				if silCount >= minSilenceFrames {
					segEnd := f - silCount + 1
					if segEnd-segStart >= minSpeechFrames {
						segs = appendSegmentBounded(segs, segStart*frameSamples, segEnd*frameSamples, padSamples, maxSamples, len(samples))
					}
					inSpeech = false
					silCount = 0
				}
			}
		}
	}
	if inSpeech {
		segEnd := numFrames - silCount
		if segEnd-segStart >= minSpeechFrames {
			segs = appendSegmentBounded(segs, segStart*frameSamples, segEnd*frameSamples, padSamples, maxSamples, len(samples))
		}
	}
	return segs
}

func appendSegmentBounded(segs []Segment, start, end, pad, maxLen, total int) []Segment {
	s := start - pad
	if s < 0 {
		s = 0
	}
	e := end + pad
	if e > total {
		e = total
	}
	// Merge overlapping with previous
	if len(segs) > 0 && s <= segs[len(segs)-1].End && (e-segs[len(segs)-1].Start) <= maxLen {
		segs[len(segs)-1].End = e
		return segs
	}
	for maxLen > 0 && e-s > maxLen {
		segs = append(segs, Segment{Start: s, End: s + maxLen})
		s += maxLen
	}
	if e > s {
		segs = append(segs, Segment{Start: s, End: e})
	}
	return segs
}
