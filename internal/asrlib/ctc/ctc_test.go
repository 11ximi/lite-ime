package ctc

import (
	"math"
	"testing"
)

func TestGreedyAndPrefixBeamSearch(t *testing.T) {
	vocab := []string{"<blank>", "ni", "hao", "ma"}
	// 5 frames: ni, ni, blank, hao, hao
	probs := [][]float64{
		{0.05, 0.85, 0.05, 0.05},
		{0.10, 0.80, 0.05, 0.05},
		{0.85, 0.05, 0.05, 0.05},
		{0.05, 0.05, 0.85, 0.05},
		{0.10, 0.05, 0.80, 0.05},
	}
	lp := make([]float32, 0, len(probs)*4)
	for _, row := range probs {
		for _, p := range row {
			lp = append(lp, float32(math.Log(p)))
		}
	}

	g := GreedyDecode(lp, len(probs), 4, 0, vocab)
	if len(g.Tokens) != 2 || g.Tokens[0] != "ni" || g.Tokens[1] != "hao" {
		t.Fatalf("unexpected greedy result: %+v", g)
	}

	hyps := PrefixBeamSearch(lp, len(probs), 4, 0, vocab, DefaultBeamOptions())
	if len(hyps) == 0 {
		t.Fatal("empty beam hypotheses")
	}
	if len(hyps[0].Tokens) != 2 || hyps[0].Tokens[0] != "ni" || hyps[0].Tokens[1] != "hao" {
		t.Fatalf("unexpected beam top-1: %+v", hyps[0])
	}
}
