package engine_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestLearnedBigramDoesNotCrossCommits(t *testing.T) {
	ud, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}
	ud.RecordCommit("", "记得王", []string{"记得", "王"})
	eng := engine.New(loadTestModel(t), engine.DefaultOptions())
	eng.SetUserDict(ud)
	sess := eng.NewSession()
	for _, step := range []struct{ input, want string }{
		{"wojide", "我记得"},
		{"w", "我"},
	} {
		got := sess.Update(step.input)
		if len(got) == 0 || got[0].Text != step.want {
			t.Fatalf("%s: want %s first, got %v", step.input, step.want, got[:min(5, len(got))])
		}
		sess.Commit(got[0])
	}
}
