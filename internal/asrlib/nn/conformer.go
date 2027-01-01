package nn

import (
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/11ximi/lite-ime/internal/asrlib/format"
)

type ffnModule struct {
	norm LayerNormLayer
	w1   LinearLayer
	w2   LinearLayer
}

type attnModule struct {
	norm LayerNormLayer
	qkv  LinearLayer
	out  LinearLayer
}

type convModule struct {
	norm   LayerNormLayer
	pw1    LinearLayer
	dw     DepthwiseConv1dLayer
	dwNorm LayerNormLayer
	pw2    LinearLayer
}

type conformerBlock struct {
	ffn1 ffnModule
	attn attnModule
	conv convModule
	ffn2 ffnModule
	norm LayerNormLayer
}

// FastConformer is a pure-Go runtime instance of FastConformer-CTC loaded from a .lasr file.
type FastConformer struct {
	Meta format.Metadata
	Arch format.ArchConfig

	subConv1 Conv2dLayer
	subConv2 Conv2dLayer
	subProj  LinearLayer
	subNorm  LayerNormLayer

	blocks []conformerBlock
	head   LinearLayer
}

// LoadFastConformer loads a FastConformer-CTC acoustic model from a parsed .lasr file.
func LoadFastConformer(f *format.File) (*FastConformer, error) {
	arch := f.Meta.Arch
	if arch.Type != "fastconformer_ctc" {
		return nil, fmt.Errorf("nn: unsupported arch %q", arch.Type)
	}
	if arch.DModel%arch.NumHeads != 0 || (arch.DModel/arch.NumHeads)%2 != 0 {
		return nil, fmt.Errorf("nn: invalid d_model=%d num_heads=%d for RoPE", arch.DModel, arch.NumHeads)
	}

	fc := &FastConformer{
		Meta:   f.Meta,
		Arch:   arch,
		blocks: make([]conformerBlock, arch.NumLayers),
	}

	var err error
	if fc.subConv1, err = loadConv2d(f, "sub.conv1", 2, 1); err != nil {
		return nil, err
	}
	if fc.subConv2, err = loadConv2d(f, "sub.conv2", 2, 1); err != nil {
		return nil, err
	}
	if fc.subProj, err = loadLinear(f, "sub.proj"); err != nil {
		return nil, err
	}
	if fc.subNorm, err = loadLayerNorm(f, "sub.norm"); err != nil {
		return nil, err
	}

	for i := 0; i < arch.NumLayers; i++ {
		prefix := fmt.Sprintf("blocks.%d.", i)
		b := &fc.blocks[i]
		if b.ffn1, err = loadFFN(f, prefix+"ffn1"); err != nil {
			return nil, err
		}
		if b.attn, err = loadAttn(f, prefix+"attn"); err != nil {
			return nil, err
		}
		if b.conv, err = loadConvMod(f, prefix+"conv"); err != nil {
			return nil, err
		}
		if b.ffn2, err = loadFFN(f, prefix+"ffn2"); err != nil {
			return nil, err
		}
		if b.norm, err = loadLayerNorm(f, prefix+"norm"); err != nil {
			return nil, err
		}
	}

	if fc.head, err = loadLinear(f, "head"); err != nil {
		return nil, err
	}
	return fc, nil
}

func loadLayerNorm(f *format.File, prefix string) (LayerNormLayer, error) {
	w, _, err := f.Float32(prefix + ".weight")
	if err != nil {
		return LayerNormLayer{}, err
	}
	b, _, err := f.Float32(prefix + ".bias")
	if err != nil {
		return LayerNormLayer{}, err
	}
	return LayerNormLayer{Weight: w, Bias: b}, nil
}

func loadLinear(f *format.File, prefix string) (LinearLayer, error) {
	w, err := f.Matrix(prefix + ".weight")
	if err != nil {
		return LinearLayer{}, err
	}
	var b []float32
	if f.Has(prefix + ".bias") {
		b, _, err = f.Float32(prefix + ".bias")
		if err != nil {
			return LinearLayer{}, err
		}
	}
	return LinearLayer{W: w, Bias: b}, nil
}

func loadConv2d(f *format.File, prefix string, stride, pad int) (Conv2dLayer, error) {
	w, shape, err := f.Float32(prefix + ".weight")
	if err != nil {
		return Conv2dLayer{}, err
	}
	if len(shape) != 4 {
		return Conv2dLayer{}, fmt.Errorf("nn: %s.weight want 4D, got %v", prefix, shape)
	}
	b, _, err := f.Float32(prefix + ".bias")
	if err != nil {
		return Conv2dLayer{}, err
	}
	return Conv2dLayer{
		OutC:   shape[0],
		InC:    shape[1],
		KH:     shape[2],
		KW:     shape[3],
		Stride: stride,
		Pad:    pad,
		Weight: w,
		Bias:   b,
	}, nil
}

func loadFFN(f *format.File, prefix string) (ffnModule, error) {
	var m ffnModule
	var err error
	if m.norm, err = loadLayerNorm(f, prefix+".norm"); err != nil {
		return m, err
	}
	if m.w1, err = loadLinear(f, prefix+".w1"); err != nil {
		return m, err
	}
	if m.w2, err = loadLinear(f, prefix+".w2"); err != nil {
		return m, err
	}
	return m, nil
}

func loadAttn(f *format.File, prefix string) (attnModule, error) {
	var m attnModule
	var err error
	if m.norm, err = loadLayerNorm(f, prefix+".norm"); err != nil {
		return m, err
	}
	if m.qkv, err = loadLinear(f, prefix+".qkv"); err != nil {
		return m, err
	}
	if m.out, err = loadLinear(f, prefix+".out"); err != nil {
		return m, err
	}
	return m, nil
}

func loadConvMod(f *format.File, prefix string) (convModule, error) {
	var m convModule
	var err error
	if m.norm, err = loadLayerNorm(f, prefix+".norm"); err != nil {
		return m, err
	}
	if m.pw1, err = loadLinear(f, prefix+".pw1"); err != nil {
		return m, err
	}
	dwW, dwShape, err := f.Float32(prefix + ".dw.weight")
	if err != nil {
		return m, err
	}
	if len(dwShape) != 2 {
		return m, fmt.Errorf("nn: %s.dw.weight want 2D [C,K], got %v", prefix, dwShape)
	}
	dwB, _, err := f.Float32(prefix + ".dw.bias")
	if err != nil {
		return m, err
	}
	m.dw = DepthwiseConv1dLayer{C: dwShape[0], K: dwShape[1], Weight: dwW, Bias: dwB}
	if m.dwNorm, err = loadLayerNorm(f, prefix+".dw_norm"); err != nil {
		return m, err
	}
	if m.pw2, err = loadLinear(f, prefix+".pw2"); err != nil {
		return m, err
	}
	return m, nil
}

// Workspace holds reusable scratch buffers across utterances to keep runtime GC near zero.
type Workspace struct {
	c1Buf    []float32
	c2Buf    []float32
	flatBuf  []float32
	x        []float32
	normBuf  []float32
	ffnBuf   []float32
	qkvBuf   []float32
	qBuf     []float32
	kBuf     []float32
	vBuf     []float32
	attnOut  []float32
	conv2D   []float32
	convDW   []float32
	tmpD     []float32
	logProbs []float32
}

func ensureCap(s []float32, n int) []float32 {
	if cap(s) >= n {
		return s[:n]
	}
	return make([]float32, n)
}

// Forward runs acoustic inference on [numFrames, InputDim] Log-Mel features and returns
// [outFrames, VocabSize] log-probabilities (backed by ws if non-nil).
func (fc *FastConformer) Forward(feats []float32, numFrames int, numThreads int, ws *Workspace) (logProbs []float32, outFrames int, err error) {
	if numFrames <= 0 {
		return nil, 0, fmt.Errorf("nn: empty feature sequence")
	}
	if len(feats) != numFrames*fc.Arch.InputDim {
		return nil, 0, fmt.Errorf("nn: feature len %d != %d*%d", len(feats), numFrames, fc.Arch.InputDim)
	}
	if numThreads <= 0 {
		numThreads = runtime.GOMAXPROCS(0)
	}
	if ws == nil {
		ws = &Workspace{}
	}

	// 1. 4x Conv2d Subsampling stem: [1, T, F] -> [C_sub, T2, F2]
	c1, t1, f1 := conv2dSiLU(ws.c1Buf, feats, numFrames, fc.Arch.InputDim, fc.subConv1, numThreads)
	ws.c1Buf = c1
	c2, t2, f2 := conv2dSiLU(ws.c2Buf, c1, t1, f1, fc.subConv2, numThreads)
	ws.c2Buf = c2
	outFrames = t2

	// Transpose [C_sub, T2, F2] -> [T2, C_sub * F2]
	cSub := fc.subConv2.OutC
	flatDim := cSub * f2
	ws.flatBuf = ensureCap(ws.flatBuf, t2*flatDim)
	flat := ws.flatBuf
	for c := 0; c < cSub; c++ {
		cPlane := c * t2 * f2
		for t := 0; t < t2; t++ {
			copy(flat[t*flatDim+c*f2:t*flatDim+(c+1)*f2], c2[cPlane+t*f2:cPlane+(t+1)*f2])
		}
	}

	d := fc.Arch.DModel
	ffnD := fc.Arch.FFNDim
	ws.x = ensureCap(ws.x, t2*d)
	ws.normBuf = ensureCap(ws.normBuf, t2*d)
	ws.ffnBuf = ensureCap(ws.ffnBuf, t2*ffnD)
	ws.qkvBuf = ensureCap(ws.qkvBuf, t2*3*d)
	ws.qBuf = ensureCap(ws.qBuf, t2*d)
	ws.kBuf = ensureCap(ws.kBuf, t2*d)
	ws.vBuf = ensureCap(ws.vBuf, t2*d)
	ws.attnOut = ensureCap(ws.attnOut, t2*d)
	ws.conv2D = ensureCap(ws.conv2D, t2*2*d)
	ws.convDW = ensureCap(ws.convDW, t2*d)
	ws.tmpD = ensureCap(ws.tmpD, t2*d)

	// Subsampling linear projection + LayerNorm
	linearSeq(ws.tmpD, flat, t2, fc.subProj, numThreads)
	layerNormSeq(ws.x, ws.tmpD, t2, d, fc.subNorm)

	// 2. Conformer blocks
	for i := range fc.blocks {
		fc.runBlock(ws, &fc.blocks[i], t2, numThreads)
	}

	// 3. CTC output head + LogSoftmax
	v := fc.Arch.VocabSize
	ws.logProbs = ensureCap(ws.logProbs, t2*v)
	linearSeq(ws.logProbs, ws.x, t2, fc.head, numThreads)
	logSoftmaxSeq(ws.logProbs, t2, v)
	return ws.logProbs, outFrames, nil
}

func (fc *FastConformer) runBlock(ws *Workspace, b *conformerBlock, tLen int, numThreads int) {
	d := fc.Arch.DModel

	// (a) Half-step FFN 1
	fc.runFFN(ws, &b.ffn1, tLen, numThreads)
	for i := range ws.x {
		ws.x[i] += 0.5 * ws.tmpD[i]
	}

	// (b) RoPE Multi-Head Self-Attention
	fc.runAttn(ws, &b.attn, tLen, numThreads)
	for i := range ws.x {
		ws.x[i] += ws.tmpD[i]
	}

	// (c) Conformer Convolution Module
	fc.runConvMod(ws, &b.conv, tLen, numThreads)
	for i := range ws.x {
		ws.x[i] += ws.tmpD[i]
	}

	// (d) Half-step FFN 2
	fc.runFFN(ws, &b.ffn2, tLen, numThreads)
	for i := range ws.x {
		ws.x[i] += 0.5 * ws.tmpD[i]
	}

	// (e) Final LayerNorm
	layerNormSeq(ws.tmpD, ws.x, tLen, d, b.norm)
	copy(ws.x, ws.tmpD)
}

func (fc *FastConformer) runFFN(ws *Workspace, m *ffnModule, tLen int, numThreads int) {
	d := fc.Arch.DModel
	layerNormSeq(ws.normBuf, ws.x, tLen, d, m.norm)
	linearSeq(ws.ffnBuf, ws.normBuf, tLen, m.w1, numThreads)
	for i, v := range ws.ffnBuf {
		ws.ffnBuf[i] = silu(v)
	}
	linearSeq(ws.tmpD, ws.ffnBuf, tLen, m.w2, numThreads)
}

func (fc *FastConformer) runAttn(ws *Workspace, m *attnModule, tLen int, numThreads int) {
	d := fc.Arch.DModel
	hCount := fc.Arch.NumHeads
	headDim := d / hCount
	win := fc.Arch.AttnWindow

	layerNormSeq(ws.normBuf, ws.x, tLen, d, m.norm)
	linearSeq(ws.qkvBuf, ws.normBuf, tLen, m.qkv, numThreads)

	// Split [T, 3*D] -> Q, K, V each [T, D]
	for t := 0; t < tLen; t++ {
		src := ws.qkvBuf[t*3*d : (t+1)*3*d]
		copy(ws.qBuf[t*d:(t+1)*d], src[0:d])
		copy(ws.kBuf[t*d:(t+1)*d], src[d:2*d])
		copy(ws.vBuf[t*d:(t+1)*d], src[2*d:3*d])
	}

	applyRoPE(ws.qBuf, tLen, hCount, headDim)
	applyRoPE(ws.kBuf, tLen, hCount, headDim)

	scale := float32(1.0 / math.Sqrt(float64(headDim)))

	runHead := func(h int) {
		scores := make([]float32, tLen)
		hOff := h * headDim
		for t := 0; t < tLen; t++ {
			j0, j1 := 0, tLen
			if win > 0 {
				if t-win > j0 {
					j0 = t - win
				}
				if t+win+1 < j1 {
					j1 = t + win + 1
				}
			}
			qt := ws.qBuf[t*d+hOff : t*d+hOff+headDim]
			maxScore := float32(-math.MaxFloat32)
			for j := j0; j < j1; j++ {
				kj := ws.kBuf[j*d+hOff : j*d+hOff+headDim]
				var dot float32
				for k := 0; k < headDim; k++ {
					dot += qt[k] * kj[k]
				}
				s := dot * scale
				scores[j] = s
				if s > maxScore {
					maxScore = s
				}
			}
			var sumExp float32
			for j := j0; j < j1; j++ {
				e := float32(math.Exp(float64(scores[j] - maxScore)))
				scores[j] = e
				sumExp += e
			}
			invSum := float32(1.0) / sumExp
			dst := ws.attnOut[t*d+hOff : t*d+hOff+headDim]
			for k := 0; k < headDim; k++ {
				dst[k] = 0
			}
			for j := j0; j < j1; j++ {
				w := scores[j] * invSum
				vj := ws.vBuf[j*d+hOff : j*d+hOff+headDim]
				for k := 0; k < headDim; k++ {
					dst[k] += w * vj[k]
				}
			}
		}
	}

	if numThreads <= 1 || hCount == 1 {
		for h := 0; h < hCount; h++ {
			runHead(h)
		}
	} else {
		var wg sync.WaitGroup
		for h := 0; h < hCount; h++ {
			wg.Add(1)
			go func(headIdx int) {
				defer wg.Done()
				runHead(headIdx)
			}(h)
		}
		wg.Wait()
	}

	linearSeq(ws.tmpD, ws.attnOut, tLen, m.out, numThreads)
}

func (fc *FastConformer) runConvMod(ws *Workspace, m *convModule, tLen int, numThreads int) {
	d := fc.Arch.DModel
	layerNormSeq(ws.normBuf, ws.x, tLen, d, m.norm)
	linearSeq(ws.conv2D, ws.normBuf, tLen, m.pw1, numThreads)

	// GLU: [T, 2*D] -> [T, D]
	for t := 0; t < tLen; t++ {
		src := ws.conv2D[t*2*d : (t+1)*2*d]
		dst := ws.normBuf[t*d : (t+1)*d]
		for i := 0; i < d; i++ {
			dst[i] = src[i] * sigmoid(src[d+i])
		}
	}

	// Depthwise Conv1d -> LayerNorm -> SiLU -> Pointwise Linear
	depthwiseConv1d(ws.convDW, ws.normBuf, tLen, m.dw)
	layerNormSeq(ws.normBuf, ws.convDW, tLen, d, m.dwNorm)
	for i, v := range ws.normBuf {
		ws.normBuf[i] = silu(v)
	}
	linearSeq(ws.tmpD, ws.normBuf, tLen, m.pw2, numThreads)
}
