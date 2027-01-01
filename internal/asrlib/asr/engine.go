package asr

import (
	"fmt"
	"strings"
	"time"

	"github.com/11ximi/lite-ime/internal/asrlib/audio"
	"github.com/11ximi/lite-ime/internal/asrlib/ctc"
	"github.com/11ximi/lite-ime/internal/asrlib/format"
	"github.com/11ximi/lite-ime/internal/asrlib/lm"
	"github.com/11ximi/lite-ime/internal/asrlib/nn"
)

// Options configures ASR inference and decoding.
type Options struct {
	NumThreads int
	UseBeam    bool
	BeamOpts   ctc.BeamOptions
	LMWeight   float64
	UseVAD     bool
	VADConfig  audio.VADConfig
}

func DefaultOptions() Options {
	return Options{
		NumThreads: 0, // auto GOMAXPROCS
		UseBeam:    true,
		BeamOpts:   ctc.DefaultBeamOptions(),
		LMWeight:   0.6,
		UseVAD:     false,
		VADConfig:  audio.DefaultVADConfig(),
	}
}

// Result holds the transcription output and runtime telemetry.
type Result struct {
	Text         string
	RawTokens    []string
	Pinyin       string
	Score        float64
	AudioSec     float64
	FeatureMs    float64
	InferMs      float64
	DecodeMs     float64
	TotalMs      float64
	RTF          float64
	InputFrames  int
	OutputFrames int
}

// Engine runs end-to-end pure-Go speech-to-text inference.
type Engine struct {
	file    *format.File
	model   *nn.FastConformer
	fbank   *audio.FbankExtractor
	lmModel *lm.Model
	opts    Options
	ws      nn.Workspace
}

// New loads a .lasr acoustic model and optional lite-ime .lm language model.
func New(lasrPath, lmPath string, opts Options) (*Engine, error) {
	f, err := format.LoadFile(lasrPath)
	if err != nil {
		return nil, fmt.Errorf("asr: load .lasr: %w", err)
	}
	fc, err := nn.LoadFastConformer(f)
	if err != nil {
		return nil, fmt.Errorf("asr: load model: %w", err)
	}
	fb, err := audio.NewFbankExtractor(f.Meta.Features)
	if err != nil {
		return nil, fmt.Errorf("asr: init fbank: %w", err)
	}
	var lmM *lm.Model
	if lmPath != "" {
		lmM, err = lm.LoadFile(lmPath)
		if err != nil {
			return nil, fmt.Errorf("asr: load .lm: %w", err)
		}
	}
	return &Engine{
		file:    f,
		model:   fc,
		fbank:   fb,
		lmModel: lmM,
		opts:    opts,
	}, nil
}

// Meta returns the loaded model metadata.
func (e *Engine) Meta() format.Metadata {
	return e.file.Meta
}

// ModelSizeBytes returns the .lasr binary file size in bytes.
func (e *Engine) ModelSizeBytes() int {
	return e.file.SizeBytes()
}

// TranscribeWAV reads a WAV file and transcribes it.
func (e *Engine) TranscribeWAV(path string) (*Result, error) {
	wav, err := audio.ReadWAVFile(path)
	if err != nil {
		return nil, err
	}
	return e.TranscribePCM(wav.Samples, wav.SampleRate)
}

// TranscribePCM transcribes mono float32 PCM samples at sampleRate.
func (e *Engine) TranscribePCM(samples []float32, sampleRate int) (*Result, error) {
	t0 := time.Now()
	targetSR := e.file.Meta.Features.SampleRate
	if sampleRate != targetSR {
		samples = audio.ResampleLinear(samples, sampleRate, targetSR)
	}
	audioSec := float64(len(samples)) / float64(targetSR)

	// Optional VAD segmentation for long recordings
	if e.opts.UseVAD && audioSec > 8.0 {
		vadCfg := e.opts.VADConfig
		vadCfg.SampleRate = targetSR
		segs := audio.DetectSpeech(samples, vadCfg)
		if len(segs) > 1 {
			return e.transcribeSegments(samples, segs, audioSec, t0)
		}
	}
	return e.transcribeSingle(samples, audioSec, t0)
}

func (e *Engine) transcribeSegments(samples []float32, segs []audio.Segment, audioSec float64, t0 time.Time) (*Result, error) {
	var texts []string
	var pinyins []string
	var tokens []string
	agg := &Result{AudioSec: audioSec}
	for _, seg := range segs {
		r, err := e.transcribeSingle(samples[seg.Start:seg.End], float64(seg.End-seg.Start)/float64(e.file.Meta.Features.SampleRate), time.Now())
		if err != nil {
			return nil, err
		}
		if r.Text != "" {
			texts = append(texts, r.Text)
		}
		if r.Pinyin != "" {
			pinyins = append(pinyins, r.Pinyin)
		}
		tokens = append(tokens, r.RawTokens...)
		agg.FeatureMs += r.FeatureMs
		agg.InferMs += r.InferMs
		agg.DecodeMs += r.DecodeMs
		agg.InputFrames += r.InputFrames
		agg.OutputFrames += r.OutputFrames
		agg.Score += r.Score
	}
	agg.Text = strings.Join(texts, "")
	agg.Pinyin = strings.Join(pinyins, " ")
	agg.RawTokens = tokens
	agg.TotalMs = float64(time.Since(t0).Microseconds()) / 1000.0
	if audioSec > 0 {
		agg.RTF = (agg.TotalMs / 1000.0) / audioSec
	}
	return agg, nil
}

func (e *Engine) transcribeSingle(samples []float32, audioSec float64, t0 time.Time) (*Result, error) {
	tf0 := time.Now()
	feats, numFrames := e.fbank.Extract(samples)
	featMs := float64(time.Since(tf0).Microseconds()) / 1000.0

	ti0 := time.Now()
	logProbs, outFrames, err := e.model.Forward(feats, numFrames, e.opts.NumThreads, &e.ws)
	if err != nil {
		return nil, err
	}
	inferMs := float64(time.Since(ti0).Microseconds()) / 1000.0

	td0 := time.Now()
	vocab := e.file.Meta.Vocab
	blankID := e.file.Meta.Arch.BlankID
	vocabSize := e.file.Meta.Arch.VocabSize
	unit := e.file.Meta.Arch.VocabUnit

	res := &Result{
		AudioSec:     audioSec,
		FeatureMs:    featMs,
		InferMs:      inferMs,
		InputFrames:  numFrames,
		OutputFrames: outFrames,
	}

	if !e.opts.UseBeam {
		h := ctc.GreedyDecode(logProbs, outFrames, vocabSize, blankID, vocab)
		res.RawTokens = h.Tokens
		res.Score = h.Score
		if unit == "pinyin" {
			res.Pinyin = strings.Join(h.Tokens, " ")
			if e.lmModel != nil {
				res.Text, _ = e.lmModel.DecodePinyin(h.Tokens, 32)
			} else {
				res.Text = res.Pinyin
			}
		} else {
			res.Text = strings.Join(h.Tokens, "")
		}
	} else {
		hyps := ctc.PrefixBeamSearch(logProbs, outFrames, vocabSize, blankID, vocab, e.opts.BeamOpts)
		if len(hyps) > 0 {
			if unit == "pinyin" {
				if e.lmModel != nil {
					res.Text, res.Pinyin, res.Score = e.lmModel.RescorePinyinHypotheses(hyps, e.opts.LMWeight)
					res.RawTokens = strings.Fields(res.Pinyin)
				} else {
					res.RawTokens = hyps[0].Tokens
					res.Pinyin = strings.Join(hyps[0].Tokens, " ")
					res.Text = res.Pinyin
					res.Score = hyps[0].Score
				}
			} else {
				// Hanzi char mode: optional lite-ime 3-gram rescoring across top-N hypotheses
				bestIdx := 0
				bestScore := hyps[0].Score
				if e.lmModel != nil && e.opts.LMWeight > 0 {
					bestScore = -1e30
					for i, h := range hyps {
						txt := strings.Join(h.Tokens, "")
						sc := h.Score + e.opts.LMWeight*e.lmModel.ScoreHanziText(txt)
						if sc > bestScore {
							bestScore = sc
							bestIdx = i
						}
					}
				}
				res.RawTokens = hyps[bestIdx].Tokens
				res.Text = strings.Join(hyps[bestIdx].Tokens, "")
				res.Score = bestScore
			}
		}
	}

	res.DecodeMs = float64(time.Since(td0).Microseconds()) / 1000.0
	res.TotalMs = float64(time.Since(t0).Microseconds()) / 1000.0
	if audioSec > 0 {
		res.RTF = (res.TotalMs / 1000.0) / audioSec
	}
	return res, nil
}
