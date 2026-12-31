package main

import (
	"math"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
)

func TestChoiceGradientAndFit(t *testing.T) {
	groups := []group{
		{list: []item{{-2, engine.ChoiceVector{2, 0, 1}}, {-3, engine.ChoiceVector{0, -1, 2}}}, gold: 1},
		{list: []item{{-10000, engine.ChoiceVector{0, -1, 2}}, {-10001, engine.ChoiceVector{1, 0, 0}}}, gold: 0},
	}
	w := engine.ChoiceVector{.1, -.3, .02}
	const l2 = .05
	before, grad := objective(groups, w, l2, nil)
	const step = 1e-5
	for i := range grad {
		a, b := w, w
		a[i] += step
		b[i] -= step
		hi, _ := objective(groups, a, l2, nil)
		lo, _ := objective(groups, b, l2, nil)
		if math.Abs((hi-lo)/(2*step)-grad[i]) > 1e-6 {
			t.Fatalf("incorrect gradient at %d", i)
		}
	}
	after, _ := objective(groups, fit(groups, l2, nil), l2, nil)
	if !(after < before) {
		t.Fatalf("no improvement %f -> %f", before, after)
	}
}
