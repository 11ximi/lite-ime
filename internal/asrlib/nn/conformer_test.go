package nn

import (
	"fmt"
	"math"
	"testing"

	"github.com/11ximi/lite-ime/internal/asrlib/format"
)

// buildDummyLASR creates a deterministic tiny FastConformer .lasr buffer in FP32 or Q8_0.
func buildDummyLASR(t *testing.T, quantize bool) []byte {
	t.Helper()
	arch := format.ArchConfig{
		Type:        "fastconformer_ctc",
		InputDim:    80,
		SubsampleCh: 8,
		DModel:      16,
		NumLayers:   2,
		NumHeads:    2,
		FFNDim:      32,
		ConvKernel:  5,
		AttnWindow:  16,
		VocabSize:   10,
		BlankID:     0,
		VocabUnit:   "pinyin",
	}
	meta := format.Metadata{
		ModelVersion: "unit-test",
		Features:     format.DefaultFeatureConfig(),
		Arch:         arch,
		Vocab:        []string{"<blank>", "a", "ba", "ni", "hao", "wo", "shi", "zhong", "wen", "ma"},
	}

	var tensors []format.WriteTensor
	seed := uint32(42)
	nextF := func() float32 {
		seed = seed*1664525 + 1013904223
		return (float32(seed>>8)/float32(1<<24) - 0.5) * 0.2
	}
	addFP32 := func(name string, shape []int, valFn func(i int) float32) {
		n := 1
		for _, d := range shape {
			n *= d
		}
		buf := make([]float32, n)
		for i := range buf {
			buf[i] = valFn(i)
		}
		tensors = append(tensors, format.WriteTensor{
			Name:  name,
			DType: format.DTypeFP32,
			Shape: shape,
			Raw:   format.EncodeFP32(buf),
		})
	}
	addLinear := func(prefix string, outD, inD int) {
		w := make([]float32, outD*inD)
		for i := range w {
			w[i] = nextF()
		}
		if quantize {
			tensors = append(tensors, format.WriteTensor{
				Name:  prefix + ".weight",
				DType: format.DTypeQ8_0,
				Shape: []int{outD, inD},
				Raw:   format.QuantizeRowQ8(w, outD, inD),
			})
		} else {
			tensors = append(tensors, format.WriteTensor{
				Name:  prefix + ".weight",
				DType: format.DTypeFP32,
				Shape: []int{outD, inD},
				Raw:   format.EncodeFP32(w),
			})
		}
		addFP32(prefix+".bias", []int{outD}, func(int) float32 { return nextF() })
	}
	addLN := func(prefix string, d int) {
		addFP32(prefix+".weight", []int{d}, func(int) float32 { return 1.0 })
		addFP32(prefix+".bias", []int{d}, func(int) float32 { return 0.0 })
	}

	addFP32("sub.conv1.weight", []int{arch.SubsampleCh, 1, 3, 3}, func(int) float32 { return nextF() })
	addFP32("sub.conv1.bias", []int{arch.SubsampleCh}, func(int) float32 { return nextF() })
	addFP32("sub.conv2.weight", []int{arch.SubsampleCh, arch.SubsampleCh, 3, 3}, func(int) float32 { return nextF() })
	addFP32("sub.conv2.bias", []int{arch.SubsampleCh}, func(int) float32 { return nextF() })
	f2 := ((arch.InputDim+1)/2 + 1) / 2 // 20
	addLinear("sub.proj", arch.DModel, arch.SubsampleCh*f2)
	addLN("sub.norm", arch.DModel)

	for i := 0; i < arch.NumLayers; i++ {
		p := fmt.Sprintf("blocks.%d.", i)
		addLN(p+"ffn1.norm", arch.DModel)
		addLinear(p+"ffn1.w1", arch.FFNDim, arch.DModel)
		addLinear(p+"ffn1.w2", arch.DModel, arch.FFNDim)

		addLN(p+"attn.norm", arch.DModel)
		addLinear(p+"attn.qkv", 3*arch.DModel, arch.DModel)
		addLinear(p+"attn.out", arch.DModel, arch.DModel)

		addLN(p+"conv.norm", arch.DModel)
		addLinear(p+"conv.pw1", 2*arch.DModel, arch.DModel)
		addFP32(p+"conv.dw.weight", []int{arch.DModel, arch.ConvKernel}, func(int) float32 { return nextF() })
		addFP32(p+"conv.dw.bias", []int{arch.DModel}, func(int) float32 { return nextF() })
		addLN(p+"conv.dw_norm", arch.DModel)
		addLinear(p+"conv.pw2", arch.DModel, arch.DModel)

		addLN(p+"ffn2.norm", arch.DModel)
		addLinear(p+"ffn2.w1", arch.FFNDim, arch.DModel)
		addLinear(p+"ffn2.w2", arch.DModel, arch.FFNDim)

		addLN(p+"norm", arch.DModel)
	}
	addLinear("head", arch.VocabSize, arch.DModel)

	raw, err := format.Marshal(meta, tensors)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return raw
}

func TestFastConformerForwardFP32AndQ8Parity(t *testing.T) {
	fFP32, err := format.OpenBytes(buildDummyLASR(t, false))
	if err != nil {
		t.Fatalf("OpenBytes fp32: %v", err)
	}
	mFP32, err := LoadFastConformer(fFP32)
	if err != nil {
		t.Fatalf("LoadFastConformer fp32: %v", err)
	}

	fQ8, err := format.OpenBytes(buildDummyLASR(t, true))
	if err != nil {
		t.Fatalf("OpenBytes q8: %v", err)
	}
	mQ8, err := LoadFastConformer(fQ8)
	if err != nil {
		t.Fatalf("LoadFastConformer q8: %v", err)
	}

	numFrames := 50
	feats := make([]float32, numFrames*80)
	for i := range feats {
		feats[i] = float32(math.Sin(float64(i) * 0.03))
	}

	lpFP32, tOut1, err := mFP32.Forward(feats, numFrames, 2, nil)
	if err != nil {
		t.Fatalf("Forward fp32: %v", err)
	}
	lpQ8, tOut2, err := mQ8.Forward(feats, numFrames, 2, nil)
	if err != nil {
		t.Fatalf("Forward q8: %v", err)
	}
	if tOut1 != 13 || tOut2 != 13 {
		t.Fatalf("expected 13 subsampled frames for 50 input frames, got %d / %d", tOut1, tOut2)
	}

	// Verify log-probabilities sum to ~1 per frame and Q8 stays close to FP32
	v := mFP32.Arch.VocabSize
	var maxDiff float64
	for frame := 0; frame < tOut1; frame++ {
		var sumP float64
		for c := 0; c < v; c++ {
			idx := frame*v + c
			sumP += math.Exp(float64(lpFP32[idx]))
			d := math.Abs(float64(lpFP32[idx] - lpQ8[idx]))
			if d > maxDiff {
				maxDiff = d
			}
		}
		if math.Abs(sumP-1.0) > 1e-4 {
			t.Fatalf("frame %d softmax sum = %f", frame, sumP)
		}
	}
	if maxDiff > 0.05 {
		t.Fatalf("FP32 vs Q8 max log-prob diff too high: %f", maxDiff)
	}
}
