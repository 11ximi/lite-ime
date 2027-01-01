package nn

import (
	"math"
	"runtime"
	"sync"

	"github.com/11ximi/lite-ime/internal/asrlib/format"
)

// LayerNormLayer holds affine parameters for LayerNorm(eps=1e-5).
type LayerNormLayer struct {
	Weight []float32
	Bias   []float32
}

// LinearLayer holds a 2D weight matrix (FP32 or Q8_0) and optional bias.
type LinearLayer struct {
	W    format.MatrixSpec
	Bias []float32
}

// Conv2dLayer holds a 2D convolution kernel [OutC, InC, KH, KW] and bias [OutC].
type Conv2dLayer struct {
	InC, OutC int
	KH, KW    int
	Stride    int
	Pad       int
	Weight    []float32
	Bias      []float32
}

// DepthwiseConv1dLayer holds a depthwise 1D convolution kernel [C, K] and bias [C].
type DepthwiseConv1dLayer struct {
	C      int
	K      int
	Weight []float32 // [C * K]
	Bias   []float32 // [C]
}

// silu computes x * sigmoid(x).
func silu(x float32) float32 {
	return x / (1.0 + float32(math.Exp(float64(-x))))
}

func sigmoid(x float32) float32 {
	return 1.0 / (1.0 + float32(math.Exp(float64(-x))))
}

// layerNormSeq applies LayerNorm(eps=1e-5) independently to each row of x [T, D] into out [T, D].
func layerNormSeq(out, x []float32, tLen, d int, ln LayerNormLayer) {
	invD := float32(1.0) / float32(d)
	for t := 0; t < tLen; t++ {
		src := x[t*d : (t+1)*d]
		dst := out[t*d : (t+1)*d]
		var sum float32
		for i := 0; i < d; i++ {
			sum += src[i]
		}
		mean := sum * invD
		var sq float32
		for i := 0; i < d; i++ {
			diff := src[i] - mean
			sq += diff * diff
		}
		invStd := float32(1.0 / math.Sqrt(float64(sq*invD)+1e-5))
		for i := 0; i < d; i++ {
			dst[i] = (src[i]-mean)*invStd*ln.Weight[i] + ln.Bias[i]
		}
	}
}

// linearSeq computes out[T, Out] = x[T, In] @ W^T + Bias using 4-way unrolled dot products
// and parallel workers across time frames when worthwhile.
func linearSeq(out, x []float32, tLen int, l LinearLayer, numThreads int) {
	inD := l.W.Cols
	outD := l.W.Rows
	if numThreads <= 0 {
		numThreads = runtime.GOMAXPROCS(0)
	}
	// Avoid goroutine overhead on tiny projections
	work := tLen * inD * outD
	if numThreads == 1 || tLen < 2 || work < 128*1024 {
		linearRange(out, x, 0, tLen, l)
		return
	}
	if numThreads > tLen {
		numThreads = tLen
	}
	var wg sync.WaitGroup
	chunk := (tLen + numThreads - 1) / numThreads
	for g := 0; g < numThreads; g++ {
		t0 := g * chunk
		if t0 >= tLen {
			break
		}
		t1 := t0 + chunk
		if t1 > tLen {
			t1 = tLen
		}
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			linearRange(out, x, start, end, l)
		}(t0, t1)
	}
	wg.Wait()
}

func linearRange(out, x []float32, t0, t1 int, l LinearLayer) {
	inD := l.W.Cols
	outD := l.W.Rows
	bias := l.Bias

	switch l.W.DType {
	case format.DTypeFP32:
		w := l.W.FP32
		for t := t0; t < t1; t++ {
			xr := x[t*inD : (t+1)*inD]
			or := out[t*outD : (t+1)*outD]
			for o := 0; o < outD; o++ {
				wr := w[o*inD : (o+1)*inD]
				var s0, s1, s2, s3 float32
				k := 0
				for ; k+3 < inD; k += 4 {
					s0 += xr[k] * wr[k]
					s1 += xr[k+1] * wr[k+1]
					s2 += xr[k+2] * wr[k+2]
					s3 += xr[k+3] * wr[k+3]
				}
				sum := (s0 + s1) + (s2 + s3)
				for ; k < inD; k++ {
					sum += xr[k] * wr[k]
				}
				if bias != nil {
					sum += bias[o]
				}
				or[o] = sum
			}
		}
	case format.DTypeQ8_0:
		q8 := l.W.Q8
		scales := l.W.Scales
		for t := t0; t < t1; t++ {
			xr := x[t*inD : (t+1)*inD]
			or := out[t*outD : (t+1)*outD]
			for o := 0; o < outD; o++ {
				wr := q8[o*inD : (o+1)*inD]
				var s0, s1, s2, s3 float32
				k := 0
				for ; k+3 < inD; k += 4 {
					s0 += xr[k] * float32(wr[k])
					s1 += xr[k+1] * float32(wr[k+1])
					s2 += xr[k+2] * float32(wr[k+2])
					s3 += xr[k+3] * float32(wr[k+3])
				}
				sum := ((s0 + s1) + (s2 + s3)) * scales[o]
				for ; k < inD; k++ {
					sum += xr[k] * float32(wr[k]) * scales[o]
				}
				if bias != nil {
					sum += bias[o]
				}
				or[o] = sum
			}
		}
	}
}

// conv2dSiLU computes Conv2d(x [InC, H, W]) + SiLU -> out [OutC, Hout, Wout], reusing dst if large enough.
func conv2dSiLU(dst, x []float32, inH, inW int, c Conv2dLayer, numThreads int) (out []float32, outH, outW int) {
	outH = (inH+2*c.Pad-c.KH)/c.Stride + 1
	outW = (inW+2*c.Pad-c.KW)/c.Stride + 1
	need := c.OutC * outH * outW
	if cap(dst) >= need {
		out = dst[:need]
	} else {
		out = make([]float32, need)
	}
	if numThreads <= 0 {
		numThreads = runtime.GOMAXPROCS(0)
	}
	if numThreads > c.OutC {
		numThreads = c.OutC
	}

	runRange := func(oc0, oc1 int) {
		inPlane := inH * inW
		outPlane := outH * outW
		kPlane := c.KH * c.KW
		for oc := oc0; oc < oc1; oc++ {
			b := c.Bias[oc]
			oBase := oc * outPlane
			wOCBase := oc * c.InC * kPlane
			for oh := 0; oh < outH; oh++ {
				ih0 := oh*c.Stride - c.Pad
				for ow := 0; ow < outW; ow++ {
					iw0 := ow*c.Stride - c.Pad
					sum := b
					for ic := 0; ic < c.InC; ic++ {
						iBase := ic * inPlane
						wBase := wOCBase + ic*kPlane
						for kh := 0; kh < c.KH; kh++ {
							ih := ih0 + kh
							if ih < 0 || ih >= inH {
								continue
							}
							iRow := iBase + ih*inW
							wRow := wBase + kh*c.KW
							for kw := 0; kw < c.KW; kw++ {
								iw := iw0 + kw
								if iw < 0 || iw >= inW {
									continue
								}
								sum += x[iRow+iw] * c.Weight[wRow+kw]
							}
						}
					}
					out[oBase+oh*outW+ow] = silu(sum)
				}
			}
		}
	}

	if numThreads <= 1 || c.OutC < 4 {
		runRange(0, c.OutC)
		return out, outH, outW
	}
	var wg sync.WaitGroup
	chunk := (c.OutC + numThreads - 1) / numThreads
	for g := 0; g < numThreads; g++ {
		oc0 := g * chunk
		if oc0 >= c.OutC {
			break
		}
		oc1 := oc0 + chunk
		if oc1 > c.OutC {
			oc1 = c.OutC
		}
		wg.Add(1)
		go func(a, b int) {
			defer wg.Done()
			runRange(a, b)
		}(oc0, oc1)
	}
	wg.Wait()
	return out, outH, outW
}

// depthwiseConv1d computes depthwise Conv1d on [T, D] with symmetric padding K/2.
func depthwiseConv1d(out, x []float32, tLen int, dw DepthwiseConv1dLayer) {
	d := dw.C
	k := dw.K
	pad := k / 2
	for t := 0; t < tLen; t++ {
		dst := out[t*d : (t+1)*d]
		copy(dst, dw.Bias)
		for ki := 0; ki < k; ki++ {
			srcT := t + ki - pad
			if srcT < 0 || srcT >= tLen {
				continue
			}
			src := x[srcT*d : (srcT+1)*d]
			for c := 0; c < d; c++ {
				dst[c] += src[c] * dw.Weight[c*k+ki]
			}
		}
	}
}

// applyRoPE applies Rotary Positional Embedding in-place on [T, H*Dh] (head-contiguous per frame).
func applyRoPE(buf []float32, tLen, numHeads, headDim int) {
	half := headDim / 2
	invFreq := make([]float64, half)
	for i := 0; i < half; i++ {
		invFreq[i] = 1.0 / math.Pow(10000.0, float64(2*i)/float64(headDim))
	}
	d := numHeads * headDim
	for t := 0; t < tLen; t++ {
		ft := float64(t)
		row := buf[t*d : (t+1)*d]
		for i := 0; i < half; i++ {
			theta := ft * invFreq[i]
			cosT := float32(math.Cos(theta))
			sinT := float32(math.Sin(theta))
			for h := 0; h < numHeads; h++ {
				base := h*headDim + 2*i
				x0 := row[base]
				x1 := row[base+1]
				row[base] = x0*cosT - x1*sinT
				row[base+1] = x0*sinT + x1*cosT
			}
		}
	}
}

// logSoftmaxSeq computes log_softmax along the last dimension of [T, V] in-place.
func logSoftmaxSeq(x []float32, tLen, v int) {
	for t := 0; t < tLen; t++ {
		row := x[t*v : (t+1)*v]
		maxV := row[0]
		for i := 1; i < v; i++ {
			if row[i] > maxV {
				maxV = row[i]
			}
		}
		var sumExp float64
		for i := 0; i < v; i++ {
			sumExp += math.Exp(float64(row[i] - maxV))
		}
		lse := maxV + float32(math.Log(sumExp))
		for i := 0; i < v; i++ {
			row[i] -= lse
		}
	}
}
