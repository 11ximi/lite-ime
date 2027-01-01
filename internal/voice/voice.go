// Package voice implements Lite IME's optional offline voice input: on-demand
// download of the sherpa-onnx runtime plus the Paraformer-zh INT8 model,
// microphone capture, and offline recognition through the bundled helper.
// Results are committed straight into the active host window.
package voice

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// PackageFileName is the voice component archive (resident helper +
	// Zipformer-CTC small zh INT8 model + ct-transformer int8 punctuation)
	// hosted on the asr-model-v4 release.
	PackageFileName = "lite-ime-voice-zipformer-ctc-small-punct-v1.zip"
	// PackageTag is the GitHub release tag hosting the voice package.
	PackageTag = "asr-model-v4"
	// PackageURL is the download location used by the Settings window.
	PackageURL = "https://github.com/11ximi/lite-ime/releases/download/" + PackageTag + "/" + PackageFileName
	// PackageSHA256 is the expected digest of the voice package archive.
	PackageSHA256 = "4e38a8b848ca7aee531be6eb2cfeaa5ba02edf23824e6fc5b2bfde5c9c6502f7"
	// PackageSizeBytes is the expected archive size (~113 MiB).
	PackageSizeBytes int64 = 118282243

	// VoiceDirName is the folder under the app data directory holding the
	// extracted voice runtime and model. The model flavour is part of the
	// name so an older component is never mistaken for this one.
	VoiceDirName = "voice-zipformer-ctc-small"

	helperExe    = "voice-helper.exe"
	engineModel  = "model.int8.onnx"
	engineTokens = "tokens.txt"
	punctModel   = "punct.int8.onnx"
	// engineORTLib is onnxruntime.dll renamed: Windows ships an old
	// onnxruntime.dll (Windows ML, IR <= 10) in System32 that wins the DLL
	// search against the app folder, so the bundled binaries import the
	// 1.28 runtime under this name instead.
	engineORTLib    = "onnxrt128.dll"
	engineCAPILib   = "sherpa-onnx-c-api.dll"
	engineProviders = "onnxruntime_providers_shared.dll"

	// voiceIdleTimeout stops the resident helper after a quiet period so the
	// ~200 MB model memory is returned to the system.
	voiceIdleTimeout = 60 * time.Second
)

// requiredFiles must exist inside the extracted voice component directory.
var requiredFiles = []string{helperExe, engineCAPILib, engineORTLib, engineProviders, engineModel, engineTokens, punctModel}

// Exact model sizes of the Zipformer-CTC small zh INT8 model and the int8
// ct-transformer punctuation model (guards against stale components).
const (
	engineModelBytes int64 = 62666860
	punctModelBytes  int64 = 75519254
)

// VoiceDir returns the on-disk voice component directory inside dataDir.
func VoiceDir(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, VoiceDirName)
}

// ModelReady reports whether dir holds a complete extracted voice component.
func ModelReady(dir string) bool {
	if dir == "" {
		return false
	}
	for _, name := range requiredFiles {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.IsDir() || st.Size() == 0 {
			return false
		}
	}
	for name, want := range map[string]int64{engineModel: engineModelBytes, punctModel: punctModelBytes} {
		if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Size() != want {
			return false
		}
	}
	return true
}

// DownloadModel downloads the voice package archive, verifies its SHA-256 and
// extracts it into dir, replacing any previous component only once the new
// archive has verified.
func DownloadModel(ctx context.Context, url, dir string, progress func(done, total int64)) error {
	if dir == "" {
		return errors.New("voice: empty component dir")
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	zipPath := dir + ".zip"
	if err := downloadVerified(ctx, url, zipPath, PackageSHA256, progress); err != nil {
		return err
	}
	defer os.Remove(zipPath)
	tmp := dir + ".extract"
	_ = os.RemoveAll(tmp)
	if err := unzipInto(zipPath, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if !ModelReady(tmp) {
		_ = os.RemoveAll(tmp)
		return errors.New("voice: package is missing required files")
	}
	_ = os.RemoveAll(dir)
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

// unzipInto extracts every file of the archive into dir (flat, base names only).
func unzipInto(zipPath, dir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("voice: open package: %w", err)
	}
	defer zr.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := filepath.Base(f.Name)
		if name == "." || name == string(filepath.Separator) || strings.HasPrefix(name, "..") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, name)
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		_, cerr := io.Copy(out, rc)
		rc.Close()
		if werr := out.Close(); cerr == nil {
			cerr = werr
		}
		if cerr != nil {
			return cerr
		}
	}
	return nil
}

// downloadClient honours environment and Windows system proxy settings.
var downloadClient = &http.Client{Transport: &http.Transport{Proxy: systemProxy}}

func downloadVerified(ctx context.Context, url, dst, wantSHA256 string, progress func(done, total int64)) error {
	if dst == "" {
		return errors.New("voice: empty download path")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("voice: download failed: HTTP %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = PackageSizeBytes
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	h := sha256.New()
	var done int64
	var lastReport time.Time
	buf := make([]byte, 256*1024)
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
		return fmt.Errorf("voice: package checksum mismatch (got %s)", got[:12])
	}
	if progress != nil {
		progress(done, total)
	}
	return os.Rename(part, dst)
}

// Engine runs offline recognition through the bundled resident voice helper
// (Zipformer-CTC small zh INT8 model + ct-transformer int8 punctuation model).
//
// The helper loads both models once and then answers wav-path requests in
// ~0.1 s. It is started when recording begins (Preload, overlapping the model
// load with the user's speech) and stopped after voiceIdleTimeout of silence
// so the ~200 MB model memory is only held while dictating.
type Engine struct {
	dir string

	// runMu serializes helper requests. A canceled transcription may still be
	// returning while the next recording is waiting to be recognized.
	runMu sync.Mutex

	mu   sync.Mutex
	p    *helperProc
	idle *time.Timer
}

type helperProc struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	out      *bufio.Reader
	ready    chan struct{}
	readyErr error
}

// NewEngine verifies dir holds the voice component and returns a recognizer.
func NewEngine(dir string) (*Engine, error) {
	if !ModelReady(dir) {
		return nil, errors.New("voice: speech component is not installed")
	}
	return &Engine{dir: dir}, nil
}

// Preload starts the resident helper so a following Transcribe does not pay
// the model load time. Safe to call repeatedly; the helper idles out after
// voiceIdleTimeout when unused.
func (e *Engine) Preload() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.p == nil {
		if _, err := e.startLocked(); err != nil {
			return
		}
	}
	e.armIdleLocked()
}

// startLocked spawns the helper and reads its ready line in the background.
func (e *Engine) startLocked() (*helperProc, error) {
	cmd := exec.Command(filepath.Join(e.dir, helperExe),
		"--tokens="+filepath.Join(e.dir, engineTokens),
		"--zipformer-ctc-model="+filepath.Join(e.dir, engineModel),
		"--punct-model="+filepath.Join(e.dir, punctModel),
		"--num-threads=4",
	)
	hideWindow(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &helperProc{cmd: cmd, stdin: stdin, out: bufio.NewReaderSize(stdout, 64*1024), ready: make(chan struct{})}
	go func() {
		line, rerr := p.out.ReadString('\n')
		if rerr != nil {
			p.readyErr = rerr
		} else if !strings.Contains(line, `"ready":true`) {
			p.readyErr = fmt.Errorf("voice: helper failed to start: %s", strings.TrimSpace(line))
		}
		close(p.ready)
	}()
	e.p = p
	return p, nil
}

func (e *Engine) armIdleLocked() {
	if e.idle != nil {
		e.idle.Stop()
	}
	e.idle = time.AfterFunc(voiceIdleTimeout, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.stopLocked()
	})
}

func (e *Engine) stopLocked() {
	if e.idle != nil {
		e.idle.Stop()
		e.idle = nil
	}
	p := e.p
	e.p = nil
	if p == nil {
		return
	}
	_ = p.stdin.Close()
	done := make(chan struct{})
	go func() {
		_ = p.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
		<-done
	}
}

// Close stops the resident helper immediately.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopLocked()
}

// discard stops the helper if it is still the current one.
func (e *Engine) discard(p *helperProc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.p == p {
		e.stopLocked()
	}
}

// Transcribe sends the captured PCM (as a temporary 16 kHz mono WAV) to the
// helper and returns the recognized, punctuated text.
func (e *Engine) Transcribe(samples []float32, sampleRate int) (string, error) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	if sampleRate != 16000 {
		samples = resampleLinear(samples, sampleRate, 16000)
	}
	f, err := os.CreateTemp("", "lite-ime-voice-*.wav")
	if err != nil {
		return "", err
	}
	wavPath := f.Name()
	defer os.Remove(wavPath)
	if err := writeWAV16(f, samples, 16000); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}

	e.mu.Lock()
	if e.p == nil {
		if _, err := e.startLocked(); err != nil {
			e.mu.Unlock()
			return "", err
		}
	}
	p := e.p
	e.mu.Unlock()

	select {
	case <-p.ready:
	case <-time.After(30 * time.Second):
		e.discard(p)
		return "", errors.New("voice: recognizer did not become ready")
	}
	if p.readyErr != nil {
		e.discard(p)
		return "", p.readyErr
	}

	if _, err := io.WriteString(p.stdin, wavPath+"\n"); err != nil {
		e.discard(p)
		return "", err
	}
	type readResult struct {
		line string
		err  error
	}
	ch := make(chan readResult, 1)
	go func() {
		line, rerr := p.out.ReadString('\n')
		ch <- readResult{line, rerr}
	}()
	var line string
	select {
	case r := <-ch:
		if r.err != nil {
			e.discard(p)
			return "", r.err
		}
		line = r.line
	case <-time.After(60 * time.Second):
		e.discard(p)
		return "", errors.New("voice: recognition timed out")
	}

	e.mu.Lock()
	e.armIdleLocked()
	e.mu.Unlock()

	var out struct {
		Text  string `json:"text"`
		Error string `json:"error"`
	}
	line = strings.TrimSpace(line)
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		return "", fmt.Errorf("voice: bad helper response: %q", line)
	}
	if out.Error != "" {
		return "", fmt.Errorf("voice: helper: %s", out.Error)
	}
	return strings.TrimSpace(out.Text), nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// resampleLinear converts mono float32 PCM between sample rates.
func resampleLinear(samples []float32, from, to int) []float32 {
	if from == to || len(samples) == 0 || from <= 0 || to <= 0 {
		return samples
	}
	outLen := int(float64(len(samples))*float64(to)/float64(from)) + 1
	out := make([]float32, outLen)
	ratio := float64(from) / float64(to)
	for i := range out {
		pos := float64(i) * ratio
		i0 := int(pos)
		if i0 >= len(samples)-1 {
			out[i] = samples[len(samples)-1]
			continue
		}
		frac := float32(pos - float64(i0))
		out[i] = samples[i0]*(1-frac) + samples[i0+1]*frac
	}
	return out
}

// writeWAV16 writes mono 16-bit PCM samples as a RIFF/WAVE stream.
func writeWAV16(w io.Writer, samples []float32, sampleRate int) error {
	dataLen := uint32(len(samples) * 2)
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], 36+dataLen)
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:], 1) // mono
	binary.LittleEndian.PutUint32(hdr[24:], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], dataLen)
	if _, err := w.Write(hdr); err != nil {
		return err
	}
	buf := make([]byte, dataLen)
	for i, s := range samples {
		v := s
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(int16(v*32767)))
	}
	_, err := w.Write(buf)
	return err
}

// Sentinel errors reported by the controller so the UI can localize them.
var (
	ErrNoSound   = errors.New("voice: no sound captured")
	ErrTooShort  = errors.New("voice: recording too short")
	ErrEmptyText = errors.New("voice: nothing recognized")
)

// RMS returns the root-mean-square level of mono PCM samples.
func RMS(samples []float32) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, v := range samples {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(samples)))
}

// WriteWAV16File writes mono 16-bit PCM samples to path (used for the last
// capture kept for troubleshooting).
func WriteWAV16File(path string, samples []float32, sampleRate int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := writeWAV16(f, samples, sampleRate); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// State describes what the voice input controller is doing.
type State int

const (
	StateIdle State = iota
	StateStarting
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
	mu    sync.Mutex
	state State
	cap   capture
	dir   string
	eng   *Engine

	// Opening a device may outlive a cancellation or a subsequent recording.
	session uint64

	// Hooks. Set once before use; invoked from the calling goroutine.
	OnState func(State)
	OnText  func(text string)
	OnError func(err error)
	// OnAudio observes the raw capture (level diagnostics / troubleshooting).
	OnAudio func(samples []float32, sampleRate int)

	// openCapture and transcribe are test seams; nil means the real device/engine.
	openCapture func() (capture, error)
	transcribe  func(samples []float32, sampleRate int) (string, error)
}

// NewController creates a controller bound to the voice component directory.
func NewController(dir string) *Controller {
	return &Controller{dir: dir}
}

// State returns the current controller state.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Recording reports whether a microphone capture is in progress.
func (c *Controller) Recording() bool { return c.State() == StateRecording }

// Toggle reports startup immediately, even if the Windows audio driver is slow.
func (c *Controller) Toggle() {
	c.mu.Lock()
	switch c.state {
	case StateIdle:
		c.beginLocked()
	case StateStarting:
		c.session++
		c.state = StateIdle
		c.mu.Unlock()
		c.emitState(StateIdle)
	case StateRecording:
		cp := c.cap
		c.cap = nil
		id := c.session
		c.state = StateTranscribing
		c.mu.Unlock()
		c.emitState(StateTranscribing)
		go c.finish(cp, id)
	case StateTranscribing:
		c.mu.Unlock()
	}
}

// BeginHold starts only an idle recorder. A late chord cancels just this
// recording, never a recording that was already in progress.
func (c *Controller) BeginHold() func() {
	c.mu.Lock()
	if c.state != StateIdle {
		c.mu.Unlock()
		return nil
	}
	id := c.beginLocked()
	return func() { c.cancel(id) }
}

// beginLocked consumes the lock. Neither the UI nor the hotkey poller waits
// on waveInOpen, buffer preparation or model loading.
func (c *Controller) beginLocked() uint64 {
	c.session++
	id := c.session
	c.state = StateStarting
	c.mu.Unlock()
	c.emitState(StateStarting)
	go c.startCapture(id)
	return id
}

func (c *Controller) startCapture(id uint64) {
	open := c.openCapture
	if open == nil {
		open = openCaptureDevice
	}
	cp, err := open()
	c.mu.Lock()
	if c.session != id || c.state != StateStarting {
		c.mu.Unlock()
		if cp != nil {
			cp.Stop()
		}
		return
	}
	if err != nil {
		c.state = StateIdle
		c.mu.Unlock()
		c.emitState(StateIdle)
		c.emitError(err)
		return
	}
	c.cap = cp
	c.state = StateRecording
	c.mu.Unlock()
	c.emitState(StateRecording)
	c.preload()
}

// Cancel discards an opening capture, an active recording or a running
// recognition without emitting text or errors.
func (c *Controller) Cancel() { c.cancel(0) }

func (c *Controller) cancel(id uint64) {
	c.mu.Lock()
	if (id != 0 && id != c.session) || (c.state != StateStarting && c.state != StateRecording && c.state != StateTranscribing) {
		c.mu.Unlock()
		return
	}
	cp := c.cap
	c.cap = nil
	c.session++ // invalidate a late device open or transcription result
	c.state = StateIdle
	c.mu.Unlock()
	c.emitState(StateIdle)
	if cp != nil {
		go cp.Stop()
	}
}

// preload warms the resident recognizer while the user starts speaking so the
// model load overlaps the utterance instead of delaying the result.
func (c *Controller) preload() {
	if c.transcribe != nil {
		return // test seam: no real engine
	}
	eng, err := c.engine()
	if err != nil {
		return
	}
	eng.Preload()
}

func (c *Controller) finish(cp capture, id uint64) {
	samples, sr := cp.Stop()
	if !c.isTranscribing(id) {
		return
	}
	if len(samples) == 0 {
		if c.endTranscribing(id) {
			c.emitError(ErrNoSound)
		}
		return
	}
	if c.OnAudio != nil {
		c.OnAudio(samples, sr)
	}
	if float64(len(samples))/float64(maxInt(sr, 1)) < 0.2 {
		if c.endTranscribing(id) {
			c.emitError(ErrTooShort)
		}
		return
	}
	if RMS(samples) < 0.0005 {
		if c.endTranscribing(id) {
			c.emitError(ErrNoSound)
		}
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
			if c.endTranscribing(id) {
				c.emitError(eerr)
			}
			return
		}
		text, err = eng.Transcribe(samples, sr)
	}
	if !c.endTranscribing(id) {
		return // canceled while recognizing: drop the result
	}
	text = strings.TrimSpace(text)
	if err != nil {
		c.emitError(err)
		return
	}
	if text == "" {
		c.emitError(ErrEmptyText)
		return
	}
	if c.OnText != nil {
		c.OnText(text)
	}
}

func (c *Controller) isTranscribing(id uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session == id && c.state == StateTranscribing
}

// endTranscribing releases the session exactly once, unless it was canceled
// or superseded.
func (c *Controller) endTranscribing(id uint64) bool {
	c.mu.Lock()
	if c.session != id || c.state != StateTranscribing {
		c.mu.Unlock()
		return false
	}
	c.state = StateIdle
	c.mu.Unlock()
	c.emitState(StateIdle)
	return true
}

func (c *Controller) engine() (*Engine, error) {
	c.mu.Lock()
	eng := c.eng
	c.mu.Unlock()
	if eng != nil {
		return eng, nil
	}
	loaded, err := NewEngine(c.dir)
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
