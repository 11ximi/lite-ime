package engine_test

import (
	"slices"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
)

func TestAbbreviationDictionarySupplement(t *testing.T) {
	m := loadTestModel(t)
	if len(m.Meta.Abbreviations) == 0 {
		t.Skip("test model has no abbreviation metadata")
	}
	e := engine.New(m, engine.DefaultOptions())
	cands := e.Decode("uc")
	if len(cands) == 0 {
		t.Fatal("expected shorthand dictionary candidates for uc")
	}
	if !slices.ContainsFunc(cands, func(c engine.Candidate) bool {
		return c.Text == "上次" || c.Text == "手册"
	}) {
		t.Fatalf("missing Wanxiang shorthand entries for uc: %+v", cands[:min(len(cands), 5)])
	}
	// Standard initials with a strong existing answer keep their top-5.
	gz := e.Decode("gz")
	if len(gz) < 5 || !slices.ContainsFunc(gz[:5], func(c engine.Candidate) bool { return c.Text == "广州" }) {
		t.Fatalf("existing standard-initial candidates were displaced: %+v", gz[:min(len(gz), 6)])
	}
}
