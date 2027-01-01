//go:build windows

package voice

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm = windows.NewLazySystemDLL("winmm.dll")

	procWaveInOpen            = winmm.NewProc("waveInOpen")
	procWaveInClose           = winmm.NewProc("waveInClose")
	procWaveInPrepareHeader   = winmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepareHeader = winmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer       = winmm.NewProc("waveInAddBuffer")
	procWaveInStart           = winmm.NewProc("waveInStart")
	procWaveInStop            = winmm.NewProc("waveInStop")
	procWaveInReset           = winmm.NewProc("waveInReset")
)

const (
	waveMapper      = ^uintptr(0) // WAVE_MAPPER
	waveFormatPCM   = 1
	callbackNull    = 0
	waveHdrSize     = unsafe.Sizeof(waveHdr{})
	captureBufDurMs = 250 // per buffer
	captureMaxSec   = 120 // hard cap, then recording stops on its own
	numCaptureBufs  = captureMaxSec * 1000 / captureBufDurMs
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

// waveHdr mirrors WAVEHDR (48 bytes on amd64).
type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

// waveInCapture records the default Windows input device through winmm's
// waveIn API using CALLBACK_NULL and position-independent buffers: all buffers
// are queued up front, so Stop only drains what the driver filled.
type waveInCapture struct {
	handle uintptr
	rate   int
	data   [][]byte
	hdrs   []waveHdr
	closed bool
}

// openCaptureDevice tries 16 kHz first (the model's native rate) and falls back
// to common device rates when the driver rejects it; the engine resamples.
func openCaptureDevice() (capture, error) {
	if err := winmm.Load(); err != nil {
		return nil, fmt.Errorf("voice: winmm unavailable: %w", err)
	}
	var lastErr error
	for _, rate := range []int{16000, 48000, 44100} {
		c, err := openWaveIn(rate)
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("voice: cannot open microphone: %w", lastErr)
}

func openWaveIn(rate int) (*waveInCapture, error) {
	wfx := waveFormatEx{
		wFormatTag:      waveFormatPCM,
		nChannels:       1,
		nSamplesPerSec:  uint32(rate),
		nAvgBytesPerSec: uint32(rate * 2),
		nBlockAlign:     2,
		wBitsPerSample:  16,
	}
	var handle uintptr
	if rc, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&handle)), waveMapper, uintptr(unsafe.Pointer(&wfx)),
		0, 0, callbackNull,
	); rc != 0 {
		return nil, fmt.Errorf("waveInOpen(%d Hz) failed: MMRESULT %d", rate, rc)
	}

	bufFrames := rate * captureBufDurMs / 1000
	c := &waveInCapture{handle: handle, rate: rate}
	c.data = make([][]byte, numCaptureBufs)
	c.hdrs = make([]waveHdr, numCaptureBufs)
	prepared := 0
	cleanup := func() {
		for i := 0; i < prepared; i++ {
			_, _, _ = procWaveInUnprepareHeader.Call(handle, uintptr(unsafe.Pointer(&c.hdrs[i])), waveHdrSize)
		}
		_, _, _ = procWaveInClose.Call(handle)
	}
	for i := 0; i < numCaptureBufs; i++ {
		b := make([]byte, bufFrames*2)
		c.data[i] = b
		h := &c.hdrs[i]
		h.lpData = uintptr(unsafe.Pointer(&b[0]))
		h.dwBufferLength = uint32(len(b))
		if rc, _, _ := procWaveInPrepareHeader.Call(handle, uintptr(unsafe.Pointer(h)), waveHdrSize); rc != 0 {
			cleanup()
			return nil, fmt.Errorf("waveInPrepareHeader failed: MMRESULT %d", rc)
		}
		prepared++
		if rc, _, _ := procWaveInAddBuffer.Call(handle, uintptr(unsafe.Pointer(h)), waveHdrSize); rc != 0 {
			cleanup()
			return nil, fmt.Errorf("waveInAddBuffer failed: MMRESULT %d", rc)
		}
	}
	if rc, _, _ := procWaveInStart.Call(handle); rc != 0 {
		cleanup()
		return nil, fmt.Errorf("waveInStart failed: MMRESULT %d", rc)
	}
	return c, nil
}

// Stop halts recording, returns every captured frame as mono float32 PCM at
// the capture rate, and releases the waveIn handle.
func (c *waveInCapture) Stop() ([]float32, int) {
	if c.closed {
		return nil, c.rate
	}
	c.closed = true
	_, _, _ = procWaveInStop.Call(c.handle)
	_, _, _ = procWaveInReset.Call(c.handle)

	total := 0
	for i := range c.hdrs {
		n := int(c.hdrs[i].dwBytesRecorded)
		if n > len(c.data[i]) {
			n = len(c.data[i])
		}
		total += n / 2
	}
	samples := make([]float32, 0, total)
	for i := range c.hdrs {
		n := int(c.hdrs[i].dwBytesRecorded)
		if n > len(c.data[i]) {
			n = len(c.data[i])
		}
		n -= n % 2
		b := c.data[i][:n]
		for j := 0; j+1 < len(b); j += 2 {
			samples = append(samples, float32(int16(binary.LittleEndian.Uint16(b[j:])))/32768.0)
		}
		_, _, _ = procWaveInUnprepareHeader.Call(c.handle, uintptr(unsafe.Pointer(&c.hdrs[i])), waveHdrSize)
	}
	_, _, _ = procWaveInClose.Call(c.handle)
	return samples, c.rate
}
