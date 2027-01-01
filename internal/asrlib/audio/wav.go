package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// WAV holds decoded mono float32 audio samples normalized to [-1, 1].
type WAV struct {
	SampleRate int
	Samples    []float32
}

// DurationSec returns the audio duration in seconds.
func (w *WAV) DurationSec() float64 {
	if w.SampleRate <= 0 {
		return 0
	}
	return float64(len(w.Samples)) / float64(w.SampleRate)
}

// ReadWAVFile reads a standard RIFF WAVE file (PCM 16/24/32-bit or IEEE float32)
// and converts it to mono float32 in [-1, 1].
func ReadWAVFile(path string) (*WAV, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return DecodeWAV(b)
}

// DecodeWAV parses a RIFF WAVE buffer into mono float32 samples.
func DecodeWAV(b []byte) (*WAV, error) {
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("audio: invalid RIFF/WAVE header")
	}
	var (
		audioFormat   uint16
		numChannels   uint16
		sampleRate    uint32
		bitsPerSample uint16
		hasFmt        bool
		dataChunk     []byte
	)

	off := 12
	for off+8 <= len(b) {
		chunkID := string(b[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(b) {
			if chunkID == "data" && off < len(b) {
				// Tolerate truncated data chunk sizes written by streaming recorders
				chunkSize = len(b) - off
			} else {
				return nil, fmt.Errorf("audio: chunk %q exceeds file bounds", chunkID)
			}
		}
		payload := b[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(payload) < 16 {
				return nil, errors.New("audio: short fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(payload[0:2])
			numChannels = binary.LittleEndian.Uint16(payload[2:4])
			sampleRate = binary.LittleEndian.Uint32(payload[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(payload[14:16])
			if audioFormat == 0xFFFE && len(payload) >= 40 {
				// WAVE_FORMAT_EXTENSIBLE: check SubFormat first 2 bytes (1=PCM, 3=IEEE float)
				audioFormat = binary.LittleEndian.Uint16(payload[24:26])
			}
			hasFmt = true
		case "data":
			dataChunk = payload
		}
		off += chunkSize
		if chunkSize%2 == 1 && off < len(b) {
			off++ // RIFF chunks are word-aligned
		}
	}

	if !hasFmt || dataChunk == nil {
		return nil, errors.New("audio: missing fmt or data chunk")
	}
	if numChannels == 0 || sampleRate == 0 {
		return nil, errors.New("audio: invalid channels or sample rate")
	}

	bytesPerSample := int(bitsPerSample) / 8
	frameStride := bytesPerSample * int(numChannels)
	if frameStride <= 0 {
		return nil, fmt.Errorf("audio: unsupported bits per sample %d", bitsPerSample)
	}
	numFrames := len(dataChunk) / frameStride
	samples := make([]float32, numFrames)
	invCh := float32(1.0) / float32(numChannels)

	switch {
	case audioFormat == 1 && bitsPerSample == 16:
		const scale = float32(1.0 / 32768.0)
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float32
			for c := 0; c < int(numChannels); c++ {
				v := int16(binary.LittleEndian.Uint16(dataChunk[base+c*2 : base+c*2+2]))
				sum += float32(v) * scale
			}
			samples[i] = sum * invCh
		}
	case audioFormat == 1 && bitsPerSample == 24:
		const scale = float32(1.0 / 8388608.0)
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float32
			for c := 0; c < int(numChannels); c++ {
				p := base + c*3
				v := int32(dataChunk[p]) | int32(dataChunk[p+1])<<8 | int32(dataChunk[p+2])<<16
				if v&0x800000 != 0 {
					v |= ^0xffffff
				}
				sum += float32(v) * scale
			}
			samples[i] = sum * invCh
		}
	case audioFormat == 1 && bitsPerSample == 32:
		const scale = float32(1.0 / 2147483648.0)
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float32
			for c := 0; c < int(numChannels); c++ {
				v := int32(binary.LittleEndian.Uint32(dataChunk[base+c*4 : base+c*4+4]))
				sum += float32(v) * scale
			}
			samples[i] = sum * invCh
		}
	case audioFormat == 3 && bitsPerSample == 32:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float32
			for c := 0; c < int(numChannels); c++ {
				v := math.Float32frombits(binary.LittleEndian.Uint32(dataChunk[base+c*4 : base+c*4+4]))
				sum += v
			}
			samples[i] = sum * invCh
		}
	default:
		return nil, fmt.Errorf("audio: unsupported WAV format=%d bits=%d", audioFormat, bitsPerSample)
	}

	return &WAV{
		SampleRate: int(sampleRate),
		Samples:    samples,
	}, nil
}

// WriteWAV16 writes mono float32 samples in [-1, 1] as 16-bit PCM WAV.
func WriteWAV16(w io.Writer, sampleRate int, samples []float32) error {
	dataSize := uint32(len(samples) * 2)
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataSize)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:24], 1) // mono
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(hdr[32:34], 2)
	binary.LittleEndian.PutUint16(hdr[34:36], 16)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataSize)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	buf := make([]byte, len(samples)*2)
	for i, s := range samples {
		if s > 1.0 {
			s = 1.0
		} else if s < -1.0 {
			s = -1.0
		}
		v := int16(math.Round(float64(s) * 32767.0))
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(v))
	}
	_, err := w.Write(buf)
	return err
}

// WriteWAV16File writes mono float32 samples to a 16-bit PCM WAV file.
func WriteWAV16File(path string, sampleRate int, samples []float32) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return WriteWAV16(f, sampleRate, samples)
}

// ResampleLinear resamples mono PCM from srcRate to dstRate using windowed-sinc / linear interpolation.
// For exact 16kHz input, it returns the input slice directly without copying.
func ResampleLinear(samples []float32, srcRate, dstRate int) []float32 {
	if srcRate == dstRate || len(samples) == 0 {
		return samples
	}
	ratio := float64(srcRate) / float64(dstRate)
	outLen := int(math.Round(float64(len(samples)) / ratio))
	if outLen <= 0 {
		return nil
	}
	out := make([]float32, outLen)
	last := len(samples) - 1
	for i := 0; i < outLen; i++ {
		pos := float64(i) * ratio
		idx := int(pos)
		if idx >= last {
			out[i] = samples[last]
			continue
		}
		frac := float32(pos - float64(idx))
		out[i] = samples[idx]*(1-frac) + samples[idx+1]*frac
	}
	return out
}
