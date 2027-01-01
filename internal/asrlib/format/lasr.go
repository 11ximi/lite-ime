package format

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"unsafe"
)

const (
	Magic      = "LASR"
	Version    = uint32(1)
	HeaderSize = 128

	TensorAlign = 64
)

// DType specifies the binary storage type of a tensor inside a .lasr file.
type DType uint32

const (
	DTypeFP32 DType = 0 // Raw little-endian float32 elements
	DTypeQ8_0 DType = 1 // Symmetric per-row (out-channel) INT8 quantization: [rows]float32 scales followed by [rows*cols]int8 weights
)

func (d DType) String() string {
	switch d {
	case DTypeFP32:
		return "fp32"
	case DTypeQ8_0:
		return "q8_0"
	default:
		return fmt.Sprintf("unknown(%d)", uint32(d))
	}
}

// FeatureConfig defines the exact acoustic frontend parameters embedded in the model.
type FeatureConfig struct {
	SampleRate int     `json:"sample_rate"` // 16000
	NumMels    int     `json:"num_mels"`    // 80
	FrameLen   int     `json:"frame_len"`   // 400 (25ms)
	FrameStep  int     `json:"frame_step"`  // 160 (10ms)
	FFTSize    int     `json:"fft_size"`    // 512
	PreEmph    float64 `json:"pre_emph"`    // 0.97
	FMin       float64 `json:"f_min"`       // 20.0
	FMax       float64 `json:"f_max"`       // 7600.0
	CMVN       string  `json:"cmvn"`        // "utterance" | "global" | "none"
}

// DefaultFeatureConfig returns the standard 16kHz 80-dim Log-Mel Fbank configuration.
func DefaultFeatureConfig() FeatureConfig {
	return FeatureConfig{
		SampleRate: 16000,
		NumMels:    80,
		FrameLen:   400,
		FrameStep:  160,
		FFTSize:    512,
		PreEmph:    0.97,
		FMin:       20.0,
		FMax:       7600.0,
		CMVN:       "utterance",
	}
}

// ArchConfig defines the FastConformer-CTC model hyperparameters.
type ArchConfig struct {
	Type        string `json:"type"`         // "fastconformer_ctc"
	InputDim    int    `json:"input_dim"`    // 80
	SubsampleCh int    `json:"subsample_ch"` // Conv2d intermediate channels (e.g. 64 or 128)
	DModel      int    `json:"d_model"`      // 192 (tiny) / 256 (small)
	NumLayers   int    `json:"num_layers"`   // 8 (tiny) / 10 (small)
	NumHeads    int    `json:"num_heads"`    // 4
	FFNDim      int    `json:"ffn_dim"`      // 768 (tiny) / 1024 (small)
	ConvKernel  int    `json:"conv_kernel"`  // 15 (odd)
	AttnWindow  int    `json:"attn_window"`  // 0 = full, >0 = symmetric local window radius in subsampled frames
	VocabSize   int    `json:"vocab_size"`   // including blank at index 0
	BlankID     int    `json:"blank_id"`     // 0
	VocabUnit   string `json:"vocab_unit"`   // "pinyin" | "char"
}

// Metadata is stored as UTF-8 JSON inside the .lasr file right after the 128-byte header.
type Metadata struct {
	ModelVersion string        `json:"model_version,omitempty"`
	TrainedAt    string        `json:"trained_at,omitempty"`
	GitCommit    string        `json:"git_commit,omitempty"`
	CorpusSpec   string        `json:"corpus_spec,omitempty"`
	Quantization string        `json:"quantization,omitempty"`
	Features     FeatureConfig `json:"features"`
	Arch         ArchConfig    `json:"arch"`
	Vocab        []string      `json:"vocab"` // index 0 = "<blank>"
}

// TensorInfo describes one named tensor in the binary tensor directory.
type TensorInfo struct {
	Name   string
	DType  DType
	Shape  []int
	Offset uint64 // byte offset relative to data section start
	Length uint64 // byte length
}

// File is a zero-pointer flat binary .lasr model backed by a single contiguous []byte slab.
type File struct {
	data      []byte
	Meta      Metadata
	Tensors   []TensorInfo
	byName    map[string]int
	dataStart uint64
}

// LoadFile loads a .lasr file into a single contiguous byte slice.
func LoadFile(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(b)
}

// OpenBytes parses a .lasr binary slab without copying weight data.
func OpenBytes(b []byte) (*File, error) {
	if len(b) < HeaderSize {
		return nil, errors.New("lasr: file too small")
	}
	if string(b[0:4]) != Magic {
		return nil, fmt.Errorf("lasr: invalid magic %q", string(b[0:4]))
	}
	ver := binary.LittleEndian.Uint32(b[4:8])
	if ver != Version {
		return nil, fmt.Errorf("lasr: unsupported version %d", ver)
	}
	metaOff := binary.LittleEndian.Uint64(b[16:24])
	metaLen := binary.LittleEndian.Uint64(b[24:32])
	dirOff := binary.LittleEndian.Uint64(b[32:40])
	dirLen := binary.LittleEndian.Uint64(b[40:48])
	dataOff := binary.LittleEndian.Uint64(b[48:56])
	dataLen := binary.LittleEndian.Uint64(b[56:64])
	tensorCount := binary.LittleEndian.Uint32(b[8:12])

	total := uint64(len(b))
	if metaOff+metaLen > total || dirOff+dirLen > total || dataOff+dataLen > total {
		return nil, errors.New("lasr: truncated sections")
	}

	var meta Metadata
	if err := json.Unmarshal(b[metaOff:metaOff+metaLen], &meta); err != nil {
		return nil, fmt.Errorf("lasr: parse metadata: %w", err)
	}

	f := &File{
		data:      b,
		Meta:      meta,
		Tensors:   make([]TensorInfo, 0, tensorCount),
		byName:    make(map[string]int, tensorCount),
		dataStart: dataOff,
	}

	// Parse binary tensor directory:
	// [nameLen:u16][name:bytes][dtype:u32][ndims:u32][dims:ndims*u32][offset:u64][length:u64]
	cur := dirOff
	dirEnd := dirOff + dirLen
	for i := uint32(0); i < tensorCount; i++ {
		if cur+2 > dirEnd {
			return nil, errors.New("lasr: truncated tensor directory")
		}
		nameLen := uint64(binary.LittleEndian.Uint16(b[cur : cur+2]))
		cur += 2
		if cur+nameLen+8 > dirEnd {
			return nil, errors.New("lasr: truncated tensor entry")
		}
		name := string(b[cur : cur+nameLen])
		cur += nameLen
		dtype := DType(binary.LittleEndian.Uint32(b[cur : cur+4]))
		ndims := int(binary.LittleEndian.Uint32(b[cur+4 : cur+8]))
		cur += 8
		if ndims < 0 || ndims > 8 || cur+uint64(ndims)*4+16 > dirEnd {
			return nil, fmt.Errorf("lasr: invalid shape for tensor %q", name)
		}
		shape := make([]int, ndims)
		for d := 0; d < ndims; d++ {
			shape[d] = int(binary.LittleEndian.Uint32(b[cur : cur+4]))
			cur += 4
		}
		off := binary.LittleEndian.Uint64(b[cur : cur+8])
		length := binary.LittleEndian.Uint64(b[cur+8 : cur+16])
		cur += 16
		if off+length > dataLen {
			return nil, fmt.Errorf("lasr: tensor %q out of data bounds", name)
		}
		f.byName[name] = len(f.Tensors)
		f.Tensors = append(f.Tensors, TensorInfo{
			Name:   name,
			DType:  dtype,
			Shape:  shape,
			Offset: off,
			Length: length,
		})
	}
	return f, nil
}

// SizeBytes returns the total binary size in bytes.
func (f *File) SizeBytes() int {
	return len(f.data)
}

// Has reports whether a named tensor exists.
func (f *File) Has(name string) bool {
	_, ok := f.byName[name]
	return ok
}

// Info returns metadata for a named tensor.
func (f *File) Info(name string) (TensorInfo, bool) {
	idx, ok := f.byName[name]
	if !ok {
		return TensorInfo{}, false
	}
	return f.Tensors[idx], true
}

// RawBytes returns a zero-copy byte slice view into the tensor's storage.
func (f *File) RawBytes(name string) ([]byte, TensorInfo, error) {
	idx, ok := f.byName[name]
	if !ok {
		return nil, TensorInfo{}, fmt.Errorf("lasr: missing tensor %q", name)
	}
	ti := f.Tensors[idx]
	start := f.dataStart + ti.Offset
	return f.data[start : start+ti.Length], ti, nil
}

// Float32 copies a DTypeFP32 tensor into a []float32 slice.
func (f *File) Float32(name string) ([]float32, []int, error) {
	raw, ti, err := f.RawBytes(name)
	if err != nil {
		return nil, nil, err
	}
	if ti.DType != DTypeFP32 {
		return nil, nil, fmt.Errorf("lasr: tensor %q is %s, want fp32", name, ti.DType)
	}
	n := len(raw) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
	}
	return out, ti.Shape, nil
}

// Q8Tensor holds a zero-copy view of a per-row quantized INT8 matrix [Rows x Cols].
type Q8Tensor struct {
	Rows   int
	Cols   int
	Scales []float32 // length Rows
	Data   []int8    // length Rows * Cols (zero-copy backed or converted)
}

// MatrixSpec describes a linear/projection weight that may be stored as FP32 or Q8_0.
type MatrixSpec struct {
	Rows   int
	Cols   int
	DType  DType
	FP32   []float32 // populated when DType == DTypeFP32
	Scales []float32 // populated when DType == DTypeQ8_0 (len Rows)
	Q8     []int8    // populated when DType == DTypeQ8_0 (len Rows*Cols)
}

// Matrix loads a 2D weight matrix [out, in] in either FP32 or Q8_0 format.
func (f *File) Matrix(name string) (MatrixSpec, error) {
	raw, ti, err := f.RawBytes(name)
	if err != nil {
		return MatrixSpec{}, err
	}
	if len(ti.Shape) != 2 {
		return MatrixSpec{}, fmt.Errorf("lasr: tensor %q has shape %v, want 2D", name, ti.Shape)
	}
	rows, cols := ti.Shape[0], ti.Shape[1]
	switch ti.DType {
	case DTypeFP32:
		if len(raw) != rows*cols*4 {
			return MatrixSpec{}, fmt.Errorf("lasr: tensor %q fp32 size mismatch", name)
		}
		w := make([]float32, rows*cols)
		for i := range w {
			w[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
		}
		return MatrixSpec{Rows: rows, Cols: cols, DType: DTypeFP32, FP32: w}, nil
	case DTypeQ8_0:
		scaleBytes := rows * 4
		if len(raw) != scaleBytes+rows*cols {
			return MatrixSpec{}, fmt.Errorf("lasr: tensor %q q8_0 size mismatch: got %d want %d", name, len(raw), scaleBytes+rows*cols)
		}
		scales := make([]float32, rows)
		for r := 0; r < rows; r++ {
			scales[r] = math.Float32frombits(binary.LittleEndian.Uint32(raw[r*4 : r*4+4]))
		}
		// Zero-copy []int8 view backed directly by the flat .lasr byte slab (zero extra allocation / GC pointers).
		qraw := raw[scaleBytes:]
		var q8 []int8
		if len(qraw) > 0 {
			q8 = unsafe.Slice((*int8)(unsafe.Pointer(&qraw[0])), len(qraw))
		}
		return MatrixSpec{Rows: rows, Cols: cols, DType: DTypeQ8_0, Scales: scales, Q8: q8}, nil
	default:
		return MatrixSpec{}, fmt.Errorf("lasr: unsupported matrix dtype %s", ti.DType)
	}
}

// WriteTensor holds an in-memory tensor to be serialized into a .lasr file.
type WriteTensor struct {
	Name  string
	DType DType
	Shape []int
	Raw   []byte
}

// QuantizeRowQ8 quantizes a row-major FP32 matrix [rows x cols] into Q8_0 raw bytes.
func QuantizeRowQ8(w []float32, rows, cols int) []byte {
	out := make([]byte, rows*4+rows*cols)
	for r := 0; r < rows; r++ {
		row := w[r*cols : (r+1)*cols]
		var maxAbs float32
		for _, v := range row {
			if v < 0 {
				v = -v
			}
			if v > maxAbs {
				maxAbs = v
			}
		}
		scale := maxAbs / 127.0
		if scale == 0 {
			scale = 1.0
		}
		binary.LittleEndian.PutUint32(out[r*4:r*4+4], math.Float32bits(scale))
		invScale := float32(1.0) / scale
		dst := out[rows*4+r*cols:]
		for c, v := range row {
			q := int(math.Round(float64(v * invScale)))
			if q > 127 {
				q = 127
			} else if q < -127 {
				q = -127
			}
			dst[c] = byte(int8(q))
		}
	}
	return out
}

// EncodeFP32 serializes a float32 slice into little-endian bytes.
func EncodeFP32(w []float32) []byte {
	out := make([]byte, len(w)*4)
	for i, v := range w {
		binary.LittleEndian.PutUint32(out[i*4:i*4+4], math.Float32bits(v))
	}
	return out
}

func alignUp(n, align uint64) uint64 {
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

// WriteFile writes a complete .lasr binary file.
func WriteFile(path string, meta Metadata, tensors []WriteTensor) error {
	b, err := Marshal(meta, tensors)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0644)
}

// Marshal builds the complete .lasr binary buffer.
func Marshal(meta Metadata, tensors []WriteTensor) ([]byte, error) {
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}

	// Build tensor directory & compute aligned offsets inside data section
	var dir []byte
	var dataOffset uint64
	offsets := make([]uint64, len(tensors))
	for i, t := range tensors {
		dataOffset = alignUp(dataOffset, TensorAlign)
		offsets[i] = dataOffset
		dataOffset += uint64(len(t.Raw))

		nameBytes := []byte(t.Name)
		if len(nameBytes) > 65535 {
			return nil, fmt.Errorf("lasr: tensor name too long: %q", t.Name)
		}
		var tmp2 [2]byte
		binary.LittleEndian.PutUint16(tmp2[:], uint16(len(nameBytes)))
		dir = append(dir, tmp2[:]...)
		dir = append(dir, nameBytes...)

		var tmp4 [4]byte
		binary.LittleEndian.PutUint32(tmp4[:], uint32(t.DType))
		dir = append(dir, tmp4[:]...)
		binary.LittleEndian.PutUint32(tmp4[:], uint32(len(t.Shape)))
		dir = append(dir, tmp4[:]...)
		for _, dim := range t.Shape {
			binary.LittleEndian.PutUint32(tmp4[:], uint32(dim))
			dir = append(dir, tmp4[:]...)
		}
		var tmp8 [8]byte
		binary.LittleEndian.PutUint64(tmp8[:], offsets[i])
		dir = append(dir, tmp8[:]...)
		binary.LittleEndian.PutUint64(tmp8[:], uint64(len(t.Raw)))
		dir = append(dir, tmp8[:]...)
	}

	metaOff := uint64(HeaderSize)
	metaLen := uint64(len(metaBytes))
	dirOff := alignUp(metaOff+metaLen, 8)
	dirLen := uint64(len(dir))
	dataOff := alignUp(dirOff+dirLen, TensorAlign)
	dataLen := dataOffset
	totalSize := dataOff + dataLen

	out := make([]byte, totalSize)
	copy(out[0:4], Magic)
	binary.LittleEndian.PutUint32(out[4:8], Version)
	binary.LittleEndian.PutUint32(out[8:12], uint32(len(tensors)))
	binary.LittleEndian.PutUint64(out[16:24], metaOff)
	binary.LittleEndian.PutUint64(out[24:32], metaLen)
	binary.LittleEndian.PutUint64(out[32:40], dirOff)
	binary.LittleEndian.PutUint64(out[40:48], dirLen)
	binary.LittleEndian.PutUint64(out[48:56], dataOff)
	binary.LittleEndian.PutUint64(out[56:64], dataLen)

	copy(out[metaOff:metaOff+metaLen], metaBytes)
	copy(out[dirOff:dirOff+dirLen], dir)
	for i, t := range tensors {
		start := dataOff + offsets[i]
		copy(out[start:start+uint64(len(t.Raw))], t.Raw)
	}
	return out, nil
}
