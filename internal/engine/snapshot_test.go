package engine_test

import (
	"fmt"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func TestIncrementalPairSnapshot(t *testing.T) {
	u, err := userdict.Open("")
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	e.SetUserDict(u)
	// No phrase entry: isolate the pair contribution to the beam score.
	record := func() { u.RecordCommit("", "我记得", []string{"我", "记得"}) }
	record()
	first := u.Snapshot()
	prior := first.Bigrams["我\t记得"]
	before := byText(t, e.Decode("wojide"), "我记得")
	record()
	after := byText(t, e.Decode("wojide"), "我记得")
	if first.Bigrams["我\t记得"] != prior || u.BigramBoost("我", "记得") <= prior || after.Score <= before.Score {
		t.Fatalf("snapshot changed or missed delta: %v -> %v", before, after)
	}
	// Missing an intermediate generation must trigger a complete refresh.
	u.RecordCommit("", "今天天气", []string{"今天", "天气"})
	record()
	got := byText(t, e.Decode("jintiantianqi"), "今天天气")
	e.SetUserDict(nil)
	cold := byText(t, e.Decode("jintiantianqi"), "今天天气")
	if got.Score <= cold.Score {
		t.Fatalf("missed pair after skipped generation: %v vs %v", got, cold)
	}
}

func BenchmarkInitialsFallback(b *testing.B) {
	m := loadTestModel(&testing.T{})
	for _, enabled := range []bool{false, true} {
		b.Run(fmt.Sprintf("enabled_%v", enabled), func(b *testing.B) {
			o := engine.DefaultOptions()
			o.InitialsFallback = enabled
			e := engine.New(m, o)
			e.WarmUp()
			inputs := []string{"sh", "zh", "zhg", "bj", "chx", "xtsrf"}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				e.Decode(inputs[i%len(inputs)])
			}
		})
	}
}
