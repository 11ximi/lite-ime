// Package voice implements Lite IME's optional offline voice input: on-demand
// download of the sherpa-onnx runtime plus the Paraformer-zh INT8 model,
// microphone capture, and offline recognition through the bundled helper.
// Results are committed straight into the active host window.
package voice

import (
	"archive/zip"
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
	// PackageFileName is the voice component archive (sherpa-onnx runtime +
	// Zipformer-CTC small zh INT8 model) hosted on the asr-model-v3 release.
	PackageFileName = "lite-ime-voice-zipformer-ctc-small-zh-v1.zip"
	// PackageTag is the GitHub release tag hosting the voice package.
	PackageTag = "asr-model-v3"
	// PackageURL is the download location used by the Settings window.
	PackageURL = "https://github.com/11ximi/lite-ime/releases/download/" + PackageTag + "/" + PackageFileName
	// PackageSHA256 is the expected digest of the voice package archive.
	PackageSHA256 = "c1d63fde4112467a2e63790ae4a2c871ee76802ee9f301a519fe5533b0329c27"
	// PackageSizeBytes is the expected archive size (~54 MiB).
	PackageSizeBytes int64 = 56509593

	// VoiceDirName is the folder under the app data directory holding the
	// extracted voice runtime and model. The model flavour is part of the
	// name so an older (Paraformer) component is never mistaken for this one.
	VoiceDirName = "voice-zipformer-ctc-small"

	engineExe    = "sherpa-onnx-offline.exe"
	engineModel  = "model.int8.onnx"
	engineTokens = "tokens.txt"
	// engineORTLib is onnxruntime.dll renamed: Windows ships an old
	// onnxruntime.dll (Windows ML, IR <= 10) in System32 that wins the DLL
	// search against the app folder, so the bundled executable imports the
	// 1.28 runtime under this name instead.
	engineORTLib = "onnxrt128.dll"
)

// requiredFiles must exist inside the extracted voice component directory.
var requiredFiles = []string{engineExe, engineModel, engineTokens, engineORTLib}

// engineModelBytes is the exact size of the Zipformer-CTC small zh INT8 model.
const engineModelBytes int64 = 62666860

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
	if st, err := os.Stat(filepath.Join(dir, engineModel)); err != nil || st.Size() != engineModelBytes {
		return false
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

// Engine runs offline recognition through the bundled sherpa-onnx executable
// (Zipformer-CTC small zh INT8 acoustic model).
type Engine struct {
	dir string
}

// NewEngine verifies dir holds the voice component and returns a recognizer.
func NewEngine(dir string) (*Engine, error) {
	if !ModelReady(dir) {
		return nil, errors.New("voice: speech component is not installed")
	}
	return &Engine{dir: dir}, nil
}

type sherpaResult struct {
	Text string `json:"text"`
}

// Transcribe writes the captured PCM as a 16 kHz mono WAV, runs the bundled
// Zipformer-CTC recognizer and returns the transcript.
func (e *Engine) Transcribe(samples []float32, sampleRate int) (string, error) {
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

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(e.dir, engineExe),
		"--print-args=false",
		"--num-threads=4",
		"--tokens="+filepath.Join(e.dir, engineTokens),
		"--zipformer-ctc-model="+filepath.Join(e.dir, engineModel),
		wavPath,
	)
	hideWindow(cmd)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("voice: recognizer failed: %v", err)
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var r sherpaResult
		if err := json.Unmarshal([]byte(line), &r); err == nil {
			return strings.TrimSpace(r.Text), nil
		}
	}
	return "", errors.New("voice: recognizer returned no text")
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
		c.emitError(ErrNoSound)
		return
	}
	if c.OnAudio != nil {
		c.OnAudio(samples, sr)
	}
	if float64(len(samples))/float64(maxInt(sr, 1)) < 0.2 {
		c.setState(StateIdle)
		c.emitError(ErrTooShort)
		return
	}
	if RMS(samples) < 0.0005 {
		c.setState(StateIdle)
		c.emitError(ErrNoSound)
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
		c.emitError(ErrEmptyText)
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
