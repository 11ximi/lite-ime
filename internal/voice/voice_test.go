package voice

import (
	"context"
	"crypto/sha256"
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
	p := filepath.Join(dir, ModelFileName)
	if ModelReady(p) {
		t.Fatal("missing file must not be ready")
	}
	if ModelReady("") {
		t.Fatal("empty path must not be ready")
	}
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(ModelSizeBytes - 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if ModelReady(p) {
		t.Fatal("truncated file must not be ready")
	}
	if err := os.Truncate(p, ModelSizeBytes); err != nil {
		t.Fatal(err)
	}
	if !ModelReady(p) {
		t.Fatal("full-size file must be ready")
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

func (f *fakeCapture) Stop() ([]float32, int) { return f.samples, 16000 }

func TestControllerToggleRecordsThenEmitsText(t *testing.T) {
	c := NewController("", "")
	c.openCapture = func() (capture, error) {
		return &fakeCapture{samples: []float32{0.1, -0.2, 0.3}}, nil
	}
	c.transcribe = func(samples []float32, sr int) (string, error) {
		if sr != 16000 || len(samples) != 3 {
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
	c := NewController("", "")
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
