package audio

import (
	"fmt"
	"math"

	"github.com/11ximi/lite-ime/internal/asrlib/format"
)

// FbankExtractor computes deterministic Log-Mel Filterbank features aligned with train/features.py.
type FbankExtractor struct {
	cfg     format.FeatureConfig
	window  []float64
	melFB   []float64 // [numMels * numBins]
	numBins int
	// Precomputed Radix-2 FFT tables
	bitRev []int
	twRe   []float64
	twIm   []float64
}

// NewFbankExtractor builds an immutable, thread-safe FbankExtractor for cfg.
func NewFbankExtractor(cfg format.FeatureConfig) (*FbankExtractor, error) {
	if cfg.FFTSize <= 0 || (cfg.FFTSize&(cfg.FFTSize-1)) != 0 {
		return nil, fmt.Errorf("audio: fft_size must be a power of 2, got %d", cfg.FFTSize)
	}
	if cfg.FrameLen <= 0 || cfg.FrameLen > cfg.FFTSize {
		return nil, fmt.Errorf("audio: invalid frame_len=%d fft_size=%d", cfg.FrameLen, cfg.FFTSize)
	}
	if cfg.FrameStep <= 0 || cfg.NumMels <= 0 {
		return nil, fmt.Errorf("audio: invalid frame_step=%d num_mels=%d", cfg.FrameStep, cfg.NumMels)
	}

	// Periodic Hann window matching torch.hann_window(frame_len, periodic=True)
	win := make([]float64, cfg.FrameLen)
	for i := 0; i < cfg.FrameLen; i++ {
		win[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(cfg.FrameLen)))
	}

	numBins := cfg.FFTSize/2 + 1
	melFB := buildHTKMelFilterbank(cfg.NumMels, cfg.FFTSize, cfg.SampleRate, cfg.FMin, cfg.FMax)

	bitRev, twRe, twIm := buildFFTTables(cfg.FFTSize)

	return &FbankExtractor{
		cfg:     cfg,
		window:  win,
		melFB:   melFB,
		numBins: numBins,
		bitRev:  bitRev,
		twRe:    twRe,
		twIm:    twIm,
	}, nil
}

// Extract computes [numFrames x NumMels] row-major float32 Log-Mel features from mono float32 PCM.
func (e *FbankExtractor) Extract(samples []float32) (feats []float32, numFrames int) {
	frameLen := e.cfg.FrameLen
	frameStep := e.cfg.FrameStep
	fftSize := e.cfg.FFTSize
	numMels := e.cfg.NumMels
	preEmph := e.cfg.PreEmph

	if len(samples) == 0 {
		return nil, 0
	}
	if len(samples) < frameLen {
		padded := make([]float32, frameLen)
		copy(padded, samples)
		samples = padded
	}
	numFrames = 1 + (len(samples)-frameLen)/frameStep
	feats = make([]float32, numFrames*numMels)

	re := make([]float64, fftSize)
	im := make([]float64, fftSize)
	power := make([]float64, e.numBins)

	for t := 0; t < numFrames; t++ {
		start := t * frameStep
		seg := samples[start : start+frameLen]

		// Pre-emphasis + periodic Hann window into FFT real buffer
		re[0] = float64(seg[0]) * e.window[0]
		for i := 1; i < frameLen; i++ {
			emph := float64(seg[i]) - preEmph*float64(seg[i-1])
			re[i] = emph * e.window[i]
		}
		for i := frameLen; i < fftSize; i++ {
			re[i] = 0
		}
		for i := 0; i < fftSize; i++ {
			im[i] = 0
		}

		e.fftInPlace(re, im)

		for k := 0; k < e.numBins; k++ {
			power[k] = re[k]*re[k] + im[k]*im[k]
		}

		dst := feats[t*numMels : (t+1)*numMels]
		for m := 0; m < numMels; m++ {
			row := e.melFB[m*e.numBins : (m+1)*e.numBins]
			var sum float64
			for k := 0; k < e.numBins; k++ {
				sum += row[k] * power[k]
			}
			if sum < 1e-10 {
				sum = 1e-10
			}
			dst[m] = float32(math.Log(sum))
		}
	}

	if e.cfg.CMVN == "utterance" && numFrames > 0 {
		applyUtteranceCMVN(feats, numFrames, numMels)
	}
	return feats, numFrames
}

func applyUtteranceCMVN(feats []float32, numFrames, dim int) {
	invT := 1.0 / float64(numFrames)
	for m := 0; m < dim; m++ {
		var sum float64
		for t := 0; t < numFrames; t++ {
			sum += float64(feats[t*dim+m])
		}
		mean := sum * invT
		var sq float64
		for t := 0; t < numFrames; t++ {
			d := float64(feats[t*dim+m]) - mean
			sq += d * d
		}
		invStd := float32(1.0 / math.Sqrt(sq*invT+1e-5))
		mean32 := float32(mean)
		for t := 0; t < numFrames; t++ {
			feats[t*dim+m] = (feats[t*dim+m] - mean32) * invStd
		}
	}
}

func hzToMelHTK(hz float64) float64 {
	return 2595.0 * math.Log10(1.0+hz/700.0)
}

func melToHzHTK(mel float64) float64 {
	return 700.0 * (math.Pow(10.0, mel/2595.0) - 1.0)
}

func buildHTKMelFilterbank(numMels, fftSize, sampleRate int, fMin, fMax float64) []float64 {
	numBins := fftSize/2 + 1
	melMin := hzToMelHTK(fMin)
	melMax := hzToMelHTK(fMax)

	hzPts := make([]float64, numMels+2)
	for i := 0; i < numMels+2; i++ {
		m := melMin + (melMax-melMin)*float64(i)/float64(numMels+1)
		hzPts[i] = melToHzHTK(m)
	}

	binFreqs := make([]float64, numBins)
	for k := 0; k < numBins; k++ {
		binFreqs[k] = float64(k) * float64(sampleRate) / float64(fftSize)
	}

	fb := make([]float64, numMels*numBins)
	for m := 0; m < numMels; m++ {
		fLeft := hzPts[m]
		fCenter := hzPts[m+1]
		fRight := hzPts[m+2]
		row := fb[m*numBins : (m+1)*numBins]
		for k := 0; k < numBins; k++ {
			f := binFreqs[k]
			if f >= fLeft && f <= fCenter && fCenter > fLeft {
				row[k] = (f - fLeft) / (fCenter - fLeft)
			} else if f > fCenter && f <= fRight && fRight > fCenter {
				row[k] = (fRight - f) / (fRight - fCenter)
			}
		}
	}
	return fb
}

func buildFFTTables(n int) (bitRev []int, twRe, twIm []float64) {
	bits := 0
	for (1 << bits) < n {
		bits++
	}
	bitRev = make([]int, n)
	for i := 0; i < n; i++ {
		rev := 0
		x := i
		for b := 0; b < bits; b++ {
			rev = (rev << 1) | (x & 1)
			x >>= 1
		}
		bitRev[i] = rev
	}
	twRe = make([]float64, n/2)
	twIm = make([]float64, n/2)
	for k := 0; k < n/2; k++ {
		angle := -2.0 * math.Pi * float64(k) / float64(n)
		twRe[k] = math.Cos(angle)
		twIm[k] = math.Sin(angle)
	}
	return bitRev, twRe, twIm
}

func (e *FbankExtractor) fftInPlace(re, im []float64) {
	n := len(re)
	for i := 0; i < n; i++ {
		j := e.bitRev[i]
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		step := n / size
		for start := 0; start < n; start += size {
			for k := 0; k < half; k++ {
				twIdx := k * step
				wr, wi := e.twRe[twIdx], e.twIm[twIdx]
				i1 := start + k
				i2 := i1 + half
				tr := wr*re[i2] - wi*im[i2]
				ti := wr*im[i2] + wi*re[i2]
				re[i2] = re[i1] - tr
				im[i2] = im[i1] - ti
				re[i1] += tr
				im[i1] += ti
			}
		}
	}
}
