// Package voice implements Lite IME's optional offline voice input: on-demand
// acoustic model download, microphone capture, and pure-Go ASR inference
// (ported from lite-asr). Recognition runs fully offline once the model is
// downloaded; results are committed straight into the active host window.
package voice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/11ximi/lite-ime/internal/asrlib/asr"
)

const (
	// ModelFileName is the acoustic model asset shipped for voice input.
	ModelFileName = "lite-asr-small-char-v1.lasr"
	// ModelTag is the GitHub release tag hosting the voice model asset.
	ModelTag = "asr-model-v1"
	// ModelURL is the download location used by the Settings window.
	ModelURL = "https://github.com/11ximi/lite-ime/releases/download/" + ModelTag + "/" + ModelFileName
	// ModelSHA256 is the expected digest of the voice model file.
	ModelSHA256 = "ae2ce72373ba55c904f12253e175fe25930c0b245821974641733108618764f0"
	// ModelSizeBytes is the expected voice model size (16.9 MB, INT8 quantized).
	ModelSizeBytes int64 = 17699612
)

// ModelPath returns the on-disk location of the voice model inside dataDir.
func ModelPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, ModelFileName)
}

// ModelReady reports whether path holds a complete voice model file.
func ModelReady(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Size() == ModelSizeBytes
}

// DownloadModel fetches the voice model into dst, verifying its SHA-256 before
// the file becomes visible at dst (write to .part then rename).
func DownloadModel(ctx context.Context, url, dst string, progress func(done, total int64)) error {
	return downloadVerified(ctx, url, dst, ModelSHA256, progress)
}

func downloadVerified(ctx context.Context, url, dst, wantSHA256 string, progress func(done, total int64)) error {
	if dst == "" {
		return errors.New("voice: empty model path")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("voice: download failed: HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = ModelSizeBytes
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	h := sha256.New()
	var done int64
	var lastReport time.Time
	buf := make([]byte, 128*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(part)
				return werr
			}
			h.Write(buf[:n])
			done += int64(n)
			if progress != nil && time.Since(lastReport) > 120*time.Millisecond {
				lastReport = time.Now()
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(part)
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA256 {
		os.Remove(part)
		return fmt.Errorf("voice: model checksum mismatch (got %s)", got[:12])
	}
	if progress != nil {
		progress(done, total)
	}
	return os.Rename(part, dst)
}

// Engine wraps the pure-Go ASR pipeline for one-shot short-utterance decoding.
type Engine struct {
	eng *asr.Engine
}

// NewEngine loads the acoustic model and optional lite-ime language model.
func NewEngine(lasrPath, lmPath string) (*Engine, error) {
	opts := asr.DefaultOptions()
	opts.UseVAD = false
	opts.UseBeam = true
	opts.LMWeight = 0.6
	e, err := asr.New(lasrPath, lmPath, opts)
	if err != nil {
		return nil, err
	}
	return &Engine{eng: e}, nil
}

// Transcribe decodes mono float32 PCM at sampleRate and returns hanzi text.
func (e *Engine) Transcribe(samples []float32, sampleRate int) (string, error) {
	res, err := e.eng.TranscribePCM(samples, sampleRate)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Text), nil
}

// State describes what the voice input controller is doing.
type State int

const (
	StateIdle State = iota
	StateRecording
	StateTranscribing
)

// capture is an in-progress microphone recording.
type capture interface {
	// Stop ends recording and returns mono float32 samples plus the capture rate.
	Stop() (samples []float32, sampleRate int)
}

// Controller owns the voice-input state machine: Toggle starts a recording,
// the next Toggle stops it, runs offline recognition, and emits the text.
type Controller struct {
	mu        sync.Mutex
	state     State
	cap       capture
	modelPath string
	lmPath    string
	eng       *Engine

	// Hooks. Set once before use; invoked from the calling goroutine.
	OnState func(State)
	OnText  func(text string)
	OnError func(err error)

	// openCapture and transcribe are test seams; nil means the real device/engine.
	openCapture func() (capture, error)
	transcribe  func(samples []float32, sampleRate int) (string, error)
}

// NewController creates a disabled controller bound to the given model files.
func NewController(modelPath, lmPath string) *Controller {
	return &Controller{modelPath: modelPath, lmPath: lmPath}
}

// State returns the current controller state.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Recording reports whether a microphone capture is in progress.
func (c *Controller) Recording() bool { return c.State() == StateRecording }

// Toggle switches between recording and recognizing.
func (c *Controller) Toggle() {
	c.mu.Lock()
	switch c.state {
	case StateIdle:
		open := c.openCapture
		if open == nil {
			open = openCaptureDevice
		}
		cp, err := open()
		if err != nil {
			c.mu.Unlock()
			c.emitError(err)
			return
		}
		c.cap = cp
		c.state = StateRecording
		c.mu.Unlock()
		c.emitState(StateRecording)
	case StateRecording:
		cp := c.cap
		c.cap = nil
		c.state = StateTranscribing
		c.mu.Unlock()
		c.emitState(StateTranscribing)
		go c.finish(cp)
	case StateTranscribing:
		// Recognition is short; ignore extra presses while it runs.
		c.mu.Unlock()
	}
}

func (c *Controller) finish(cp capture) {
	samples, sr := cp.Stop()
	if len(samples) == 0 {
		c.setState(StateIdle)
		c.emitError(errors.New("voice: no audio captured"))
		return
	}
	var (
		text string
		err  error
	)
	if fn := c.transcribe; fn != nil {
		text, err = fn(samples, sr)
	} else {
		eng, eerr := c.engine()
		if eerr != nil {
			c.setState(StateIdle)
			c.emitError(eerr)
			return
		}
		text, err = eng.Transcribe(samples, sr)
	}
	text = strings.TrimSpace(text)
	c.setState(StateIdle)
	if err != nil {
		c.emitError(err)
		return
	}
	if text == "" {
		c.emitError(errors.New("voice: nothing recognized"))
		return
	}
	if c.OnText != nil {
		c.OnText(text)
	}
}

func (c *Controller) engine() (*Engine, error) {
	c.mu.Lock()
	eng := c.eng
	c.mu.Unlock()
	if eng != nil {
		return eng, nil
	}
	loaded, err := NewEngine(c.modelPath, c.lmPath)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.eng == nil {
		c.eng = loaded
	}
	eng = c.eng
	c.mu.Unlock()
	return eng, nil
}

func (c *Controller) setState(s State) {
	c.mu.Lock()
	c.state = s
	c.mu.Unlock()
	c.emitState(s)
}

func (c *Controller) emitState(s State) {
	if c.OnState != nil {
		c.OnState(s)
	}
}

func (c *Controller) emitText(text string) {
	if c.OnText != nil {
		c.OnText(text)
	}
}

func (c *Controller) emitError(err error) {
	if c.OnError != nil {
		c.OnError(err)
	}
}
