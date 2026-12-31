package engine_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/pinyin"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestSingleLetterInitialUsesUnigramFrequency(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	cands := eng.Decode("l")
	if len(cands) == 0 || cands[0].Text != "了" {
		var got []string
		for i, c := range cands {
			if i >= 5 {
				break
			}
			got = append(got, c.Text)
		}
		t.Fatalf("single-letter initial l should rank 了 first by unigram, got %v", got)
	}
}

func TestFuzzyUserDictLookupAcrossVariants(t *testing.T) {
	m := loadTestModel(t)
	opts := engine.DefaultOptions()
	opts.Fuzzy = pinyin.CommonFuzzyConfig()
	eng := engine.New(m, opts)
	ud, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}
	eng.SetUserDict(ud)

	find := func(raw, text string) engine.Candidate {
		for _, c := range eng.Decode(raw) {
			if c.Text == text && c.IsFull {
				return c
			}
		}
		t.Fatalf("missing %q in %q candidates", text, raw)
		return engine.Candidate{}
	}
	typing := find("dazi", "打字")
	approx := find("dazhi", "大致")
	for range 8 {
		eng.Commit(typing)
	}
	for range 3 {
		eng.Commit(approx)
	}

	// The user learned 打字 under da'zi, but types the fuzzy spelling dazhi.
	// Its learned preference must be found via fuzzy rewrites of the typed key.
	got := eng.Decode("dazhi")
	if len(got) == 0 || got[0].Text != "打字" {
		var names []string
		for i, c := range got {
			if i >= 5 {
				break
			}
			names = append(names, c.Text)
		}
		t.Fatalf("fuzzy typed dazhi should rank learned 打字 first, got %v", names)
	}
}
