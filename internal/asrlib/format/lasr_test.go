package format

import (
	"math"
	"testing"
)

func TestRoundTripFP32AndQ8(t *testing.T) {
	meta := Metadata{
		ModelVersion: "test-v1",
		Features:     DefaultFeatureConfig(),
		Arch: ArchConfig{
			Type:      "fastconformer_ctc",
			InputDim:  80,
			DModel:    64,
			NumLayers: 2,
			NumHeads:  4,
			FFNDim:    128,
			VocabSize: 4,
			VocabUnit: "pinyin",
		},
		Vocab: []string{"<blank>", "ni", "hao", "ma"},
	}

	fp := []float32{0.5, -1.25, 2.0, -0.125, 3.0, -2.5}
	q8Raw := QuantizeRowQ8(fp, 2, 3)

	raw, err := Marshal(meta, []WriteTensor{
		{Name: "bias", DType: DTypeFP32, Shape: []int{3}, Raw: EncodeFP32([]float32{0.1, -0.2, 0.3})},
		{Name: "proj.weight", DType: DTypeQ8_0, Shape: []int{2, 3}, Raw: q8Raw},
	})
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	f, err := OpenBytes(raw)
	if err != nil {
		t.Fatalf("OpenBytes failed: %v", err)
	}
	if f.Meta.ModelVersion != "test-v1" || len(f.Meta.Vocab) != 4 {
		t.Fatalf("unexpected meta: %+v", f.Meta)
	}

	bias, shape, err := f.Float32("bias")
	if err != nil || len(shape) != 1 || shape[0] != 3 || math.Abs(float64(bias[1]+0.2)) > 1e-6 {
		t.Fatalf("unexpected bias: %v %v %v", bias, shape, err)
	}

	m, err := f.Matrix("proj.weight")
	if err != nil {
		t.Fatalf("Matrix failed: %v", err)
	}
	if m.DType != DTypeQ8_0 || m.Rows != 2 || m.Cols != 3 {
		t.Fatalf("unexpected matrix header: %+v", m)
	}
	for r := 0; r < 2; r++ {
		for c := 0; c < 3; c++ {
			deq := float32(m.Q8[r*3+c]) * m.Scales[r]
			orig := fp[r*3+c]
			if math.Abs(float64(deq-orig)) > 0.03 {
				t.Fatalf("dequant mismatch at (%d,%d): got %f want %f", r, c, deq, orig)
			}
		}
	}
}
