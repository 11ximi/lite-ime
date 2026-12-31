package engine_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/userdict"
)

type goldenFile struct {
	Cases []struct {
		ID            string   `json:"id"`
		Input         string   `json:"input"`
		ExpectTop1    string   `json:"expect_top1,omitempty"`
		ExpectTop1In  []string `json:"expect_top1_in,omitempty"`
		ExpectTop5    string   `json:"expect_top5,omitempty"`
		ForbidTop1    []string `json:"forbid_top1,omitempty"`
		MinCandidates int      `json:"min_candidates,omitempty"`
		Category      string   `json:"category"`
	} `json:"cases"`
}

func TestGoldenRegressionSuite(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())

	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden.json"))
	if err != nil {
		t.Fatalf("read golden.json: %v", err)
	}
	var gf goldenFile
	if err := json.Unmarshal(b, &gf); err != nil {
		t.Fatalf("parse golden.json: %v", err)
	}

	for _, gc := range gf.Cases {
		t.Run(gc.ID, func(t *testing.T) {
			cands := eng.Decode(gc.Input)
			top1 := ""
			if len(cands) > 0 {
				top1 = cands[0].Text
			}
			var top5 []string
			for i := 0; i < len(cands) && i < 5; i++ {
				top5 = append(top5, cands[i].Text)
			}
			if gc.ExpectTop1 != "" && top1 != gc.ExpectTop1 {
				t.Errorf("input %q: top1=%q, want %q (top5=%v)", gc.Input, top1, gc.ExpectTop1, top5)
			}
			if len(gc.ExpectTop1In) > 0 {
				ok := false
				for _, w := range gc.ExpectTop1In {
					if top1 == w {
						ok = true
						break
					}
				}
				if !ok {
					t.Errorf("input %q: top1=%q, want one of %v (top5=%v)", gc.Input, top1, gc.ExpectTop1In, top5)
				}
			}
			if gc.ExpectTop5 != "" {
				ok := false
				for _, w := range top5 {
					if w == gc.ExpectTop5 {
						ok = true
						break
					}
				}
				if !ok {
					t.Errorf("input %q: %q not in top5 %v", gc.Input, gc.ExpectTop5, top5)
				}
			}
			for _, fb := range gc.ForbidTop1 {
				if top1 == fb {
					t.Errorf("input %q: forbidden top1 %q (top5=%v)", gc.Input, top1, top5)
				}
			}
			if gc.MinCandidates > 0 && len(cands) < gc.MinCandidates {
				t.Errorf("input %q: got %d candidates, want >= %d", gc.Input, len(cands), gc.MinCandidates)
			}
		})
	}
}

func BenchmarkDecodeShort(b *testing.B) {
	m := loadTestModel(&testing.T{})
	eng := engine.New(m, engine.DefaultOptions())
	inputs := []string{"an", "xian", "jiekou", "ces", "caoz", "bzd", "docker"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng.Decode(inputs[i%len(inputs)])
	}
}

func BenchmarkDecodeLongSentence(b *testing.B) {
	m := loadTestModel(&testing.T{})
	eng := engine.New(m, engine.DefaultOptions())
	inputs := []string{
		"jintiantianqizhenhao",
		"ceshihuanjingyijingbushuhaole",
		"buhaoyisigangcaizaishangban",
		"zhegefanganfeichangheli",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng.Decode(inputs[i%len(inputs)])
	}
}

func populateBenchUserDict(n int) *userdict.Store {
	ud, _ := userdict.Open("")
	syls := []string{"ce", "shi", "wo", "ji", "de", "ni", "hao", "zhong", "guo", "ren", "da", "xiao", "kai", "fa", "xi", "tong"}
	for i := 0; i < n; i++ {
		k := fmt.Sprintf("%s'%s", syls[i%len(syls)], syls[(i/16)%len(syls)])
		w1 := fmt.Sprintf("词%04d", i%500)
		w2 := fmt.Sprintf("组%04d", (i+7)%500)
		ud.RecordCommit(k, w1+w2, []string{w1, w2})
	}
	ud.RecordCommit("xi'tong'shu'ru'fa", "系统输入法", []string{"系统", "输入法"})
	return ud
}

func BenchmarkDecodeWithUserDict(b *testing.B) {
	m := loadTestModel(&testing.T{})
	inputs := []string{
		"jintiantianqizhenhao",
		"ceshihuanjingyijingbushuhaole",
		"wjide",
		"nzhidao",
		"bzhidao",
		"xtsrf",
	}
	for _, size := range []int{0, 1000, 10000} {
		b.Run(fmt.Sprintf("entries_%d", size), func(b *testing.B) {
			eng := engine.New(m, engine.DefaultOptions())
			if size > 0 {
				eng.SetUserDict(populateBenchUserDict(size))
			} else {
				ud, _ := userdict.Open("")
				eng.SetUserDict(ud)
			}
			// Warm up compiled snapshot once outside timed loop
			eng.Decode("nihao")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				eng.Decode(inputs[i%len(inputs)])
			}
		})
	}
}

func BenchmarkKeystrokeSequenceWithUserDict(b *testing.B) {
	m := loadTestModel(&testing.T{})
	eng := engine.New(m, engine.DefaultOptions())
	eng.SetUserDict(populateBenchUserDict(1000))
	eng.Decode("nihao")
	seq := "jintiantianqizhenhao"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess := eng.NewSession()
		for k := 1; k <= len(seq); k++ {
			sess.Update(seq[:k])
		}
	}
}
