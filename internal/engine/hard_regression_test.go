package engine_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
)

func TestTypoRecoveryForSegmentableWords(t *testing.T) {
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	cases := []struct{ input, want string }{
		{"zhegexioaguo", "这个效果"}, // swap inside xiao still parses as xi'o'a
		{"yibanoyu", "一般有"},      // swap inside you parses as o'yu
		{"zhiliede", "之类的"},      // swap creates the valid syllable lie
		{"gongzoude", "工作的"},
	}
	for _, tc := range cases {
		got := e.Decode(tc.input)
		if len(got) == 0 || got[0].Text != tc.want {
			t.Fatalf("%s: want %q first, got %+v", tc.input, tc.want, got[:min(len(got), 3)])
		}
		if !got[0].Corrected {
			t.Fatalf("%s: corrected candidate not marked", tc.input)
		}
		// The clean spelling must still pick the same first candidate.
		clean := e.Decode(cleanSpelling(tc.input, tc.want))
		if len(clean) == 0 || clean[0].Text != tc.want {
			t.Fatalf("clean spelling for %s changed: %+v", tc.input, clean[:min(len(clean), 3)])
		}
	}
}

func cleanSpelling(typo, want string) string {
	switch typo {
	case "zhegexioaguo":
		return "zhegexiaoguo"
	case "yibanoyu":
		return "yibanyou"
	case "zhiliede":
		return "zhileide"
	case "gongzoude":
		return "gongzuode"
	}
	return want
}

func TestLongInputStillOffersFullCandidatePages(t *testing.T) {
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	cands := e.Decode("jintiantianqiwomenyiqiqugongyuanwanba")
	full := 0
	for _, c := range cands {
		if c.IsFull {
			full++
		}
	}
	if full <= 8 {
		t.Fatalf("long input returned only %d complete candidates (candidates=%d)", full, len(cands))
	}
}
