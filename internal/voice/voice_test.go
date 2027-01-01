package voice

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestModelReady(t *testing.T) {
	dir := t.TempDir()
	if ModelReady(dir) {
		t.Fatal("empty dir must not be ready")
	}
	if ModelReady("") {
		t.Fatal("empty path must not be ready")
	}
	for _, name := range requiredFiles {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if size, ok := map[string]int64{engineModel: engineModelBytes, punctModel: punctModelBytes}[name]; ok {
			if err := f.Truncate(size); err != nil {
				t.Fatal(err)
			}
		} else if _, err := f.WriteString("x"); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if !ModelReady(dir) {
		t.Fatal("dir with all required files must be ready")
	}
	// A wrong-sized model (e.g. another flavour) must not be ready.
	if err := os.Truncate(filepath.Join(dir, engineModel), engineModelBytes-1); err != nil {
		t.Fatal(err)
	}
	if ModelReady(dir) {
		t.Fatal("dir with a wrong-sized model must not be ready")
	}
	if err := os.Remove(filepath.Join(dir, engineModel)); err != nil {
		t.Fatal(err)
	}
	if ModelReady(dir) {
		t.Fatal("dir missing the model must not be ready")
	}
}

func TestWriteWAV16AndResample(t *testing.T) {
	var buf bytes.Buffer
	if err := writeWAV16(&buf, []float32{0.5, -0.5}, 16000); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if len(b) != 44+4 {
		t.Fatalf("wav size = %d, want 48", len(b))
	}
	if string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		t.Fatalf("bad wav header %q", b[:12])
	}
	if got := int(binary.LittleEndian.Uint32(b[24:28])); got != 16000 {
		t.Fatalf("sample rate = %d", got)
	}
	if got := int16(binary.LittleEndian.Uint16(b[44:46])); got != 16383 {
		t.Fatalf("first sample = %d", got)
	}
	// 8 kHz -> 16 kHz doubles the sample count.
	if got := len(resampleLinear([]float32{0, 1, 0, -1}, 8000, 16000)); got < 8 {
		t.Fatalf("resampled length = %d, want >= 8", got)
	}
	if got := resampleLinear([]float32{1, 2}, 16000, 16000); len(got) != 2 {
		t.Fatalf("same-rate resample changed length: %d", len(got))
	}
}

func TestDownloadVerified(t *testing.T) {
	payload := []byte("lite-asr voice model payload")
	sum := sha256.Sum256(payload)
	want := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "voice.lasr")

	// Checksum mismatch must not leave any file behind.
	if err := downloadVerified(context.Background(), srv.URL+"/m", dst, "00", nil); err == nil {
		t.Fatal("expected checksum mismatch")
	}
	for _, p := range []string{dst, dst + ".part"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s must not exist after checksum mismatch", p)
		}
	}

	// HTTP errors surface as errors.
	if err := downloadVerified(context.Background(), srv.URL+"/missing", dst, want, nil); err == nil {
		t.Fatal("expected HTTP error")
	}

	// Success path: bytes on disk, progress reports the final total.
	var lastDone, lastTotal int64
	if err := downloadVerified(context.Background(), srv.URL+"/m", dst, want, func(done, total int64) {
		lastDone, lastTotal = done, total
	}); err != nil {
		t.Fatalf("download: %v", err)
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("progress = %d/%d, want %d/%d", lastDone, lastTotal, len(payload), len(payload))
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("downloaded bytes = %q", got)
	}
}

type fakeCapture struct{ samples []float32 }

func voicedSamples() []float32 {
	s := make([]float32, 8000)
	for i := range s {
		s[i] = 0.1
	}
	return s
}

func (f *fakeCapture) Stop() ([]float32, int) { return f.samples, 16000 }

func TestControllerToggleRecordsThenEmitsText(t *testing.T) {
	c := NewController("")
	c.openCapture = func() (capture, error) {
		return &fakeCapture{samples: voicedSamples()}, nil
	}
	c.transcribe = func(samples []float32, sr int) (string, error) {
		if sr != 16000 || len(samples) != 8000 {
			t.Errorf("transcribe got %d samples at %d Hz", len(samples), sr)
		}
		return " 你好世界 ", nil
	}

	var states []State
	textCh := make(chan string, 1)
	c.OnState = func(s State) { states = append(states, s) }
	c.OnText = func(text string) { textCh <- text }

	c.Toggle()
	if c.State() != StateRecording {
		t.Fatalf("state after first toggle = %v, want recording", c.State())
	}
	c.Toggle()
	select {
	case text := <-textCh:
		if text != "你好世界" {
			t.Fatalf("text = %q, want trimmed 你好世界", text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for transcribed text")
	}
	if c.State() != StateIdle {
		t.Fatalf("state after transcription = %v, want idle", c.State())
	}
	want := []State{StateRecording, StateTranscribing, StateIdle}
	if len(states) != len(want) {
		t.Fatalf("states = %v, want %v", states, want)
	}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("states = %v, want %v", states, want)
		}
	}
}

func TestControllerReportsEmptyCapture(t *testing.T) {
	c := NewController("")
	c.openCapture = func() (capture, error) { return &fakeCapture{}, nil }
	errCh := make(chan error, 1)
	c.OnError = func(err error) { errCh <- err }
	c.OnText = func(string) { t.Error("no text expected for empty capture") }

	c.Toggle()
	c.Toggle()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected an error for empty capture")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error")
	}
	if c.State() != StateIdle {
		t.Fatalf("state = %v, want idle", c.State())
	}
}

func TestUnzipInto(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "pkg.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"sherpa-onnx-offline.exe", "sub/tokens.txt"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("payload-" + name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := unzipInto(zipPath, out); err != nil {
		t.Fatalf("unzipInto: %v", err)
	}
	// Nested entries land flat under out; content is preserved.
	for name, want := range map[string]string{
		"sherpa-onnx-offline.exe": "payload-sherpa-onnx-offline.exe",
		"tokens.txt":              "payload-sub/tokens.txt",
	} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}
