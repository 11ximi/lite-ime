package engine_test

import (
	"math"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
)

func TestChoiceRankerScopeAndUsage(t *testing.T) {
	m := loadTestModel(t)
	if m.Meta.Rank == nil {
		t.Skip("test model has no trained choice ranker")
	}
	base := *m
	base.Meta.Rank = nil
	plain := engine.New(&base, engine.DefaultOptions())
	ranked := engine.New(m, engine.DefaultOptions())

	// A complete multi-word sentence keeps the trigram model's choice and scores.
	const sentence = "jintiantianqizhenhao"
	a, b := plain.Decode(sentence), ranked.Decode(sentence)
	if len(a) == 0 || len(b) == 0 || a[0].Text != b[0].Text || a[0].Text != "今天天气真好" {
		t.Fatalf("sentence changed: handled=%q ranked=%q", a[0].Text, b[0].Text)
	}
	for i := range a {
		if i >= len(b) || a[i].Text != b[i].Text || math.Abs(a[i].Score-b[i].Score) > 1e-9 {
			t.Fatalf("sentence rank %d changed: %+v vs %+v", i, a[i], b[i])
		}
	}

	// A short word query uses the learned listwise parameters. The base
	// reranker contributes nothing to two-character words with no boundaries.
	word := ranked.Decode("shijian")
	used := false
	for _, c := range word {
		if c.Text == "事件" && c.RankDelta != 0 {
			used = true
		}
	}
	if !used {
		t.Fatalf("short word did not use the trained ranker: %+v", word[:min(3, len(word))])
	}
}
