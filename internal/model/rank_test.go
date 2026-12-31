package model

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRankTrailer(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.lm")
	path := filepath.Join(dir, "new.lm")
	if err := WriteFile(base, &BuildData{
		Meta:     Metadata{ModelVersion: "test"},
		Vocab:    []BuildVocab{{Word: "<BOS>"}, {Word: "<EOS>"}, {Word: "山", CharLen: 1, LexiconLogProb: -2.25, LogProb: -3.5, Backoff: -0.5}},
		Bigrams:  []BuildBigram{{W1: 0, W2: 2, LogProb: -2.75}},
		Trigrams: []BuildTrigram{{W1: 0, W2: 2, W3: 1, LogProb: -1.5}},
	}); err != nil {
		t.Fatal(err)
	}
	m, err := LoadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	r := RankModel{Schema: "test", Weights: []float64{.5, -.25}, Scale: .25, Examples: 2}
	if err := m.WriteWithRank(path, r); err != nil {
		t.Fatal(err)
	}
	if err := m.WriteWithRank(base, r); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote training model", err)
	}
	ranked, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.Meta.Rank != nil || ranked.Meta.ModelVersion != "test" || !reflect.DeepEqual(ranked.Meta.Rank, &r) {
		t.Fatal(ranked.Meta)
	}
	if ranked.LexiconLogProb(1) != 0 || ranked.LexiconLogProb(2) != -2.25 || ranked.LexiconLogProb(3) != 0 || ranked.Score3(0, 2, 1) != -1.5 || ranked.Score2(0, 2) != -2.75 || ranked.Word(2) != "山" {
		t.Fatal("model data lost")
	}
}
