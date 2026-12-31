package engine_test

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/userdict"
)

func byText(t *testing.T, list []engine.Candidate, word string) engine.Candidate {
	t.Helper()
	for _, c := range list {
		if c.Text == word && c.IsFull {
			return c
		}
	}
	t.Fatalf("missing complete candidate %q: %v", word, list[:min(len(list), 5)])
	return engine.Candidate{}
}

func TestPreferenceEvidenceAndReversal(t *testing.T) {
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	path := filepath.Join(t.TempDir(), "dict.json")
	u, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e.SetUserDict(u)
	sess := e.NewSession()
	base := sess.Update("shijian")
	first, other := byText(t, base, "时间"), byText(t, base, "事件")
	snap := u.Snapshot()
	e.Commit(other)
	if snap != u.Snapshot() {
		t.Fatal("phrase-only update rebuilt LM snapshot")
	}
	updated := sess.Update("shijian")
	if updated[0].Text != "时间" {
		t.Fatalf("one choice changed first: %v", updated[0])
	}
	got := byText(t, updated, "事件")
	matches := u.LookupByPinyin(other.PinyinKey)
	if len(matches) != 1 || matches[0].Count != 1 {
		t.Fatal(matches)
	}
	want := other.Score + (first.Score-other.Score)*matches[0].Confidence + matches[0].Boost
	if math.Abs(got.Score-want) > 1e-6 {
		t.Fatalf("duplicate preference contribution, got %v want %.6f", got, want)
	}
	for range 4 {
		e.Commit(other)
	}
	if got := sess.Update("shijian")[0]; got.Text != "事件" {
		t.Fatal(got)
	}
	if err := u.Save(); err != nil {
		t.Fatal(err)
	}
	u, err = userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e.SetUserDict(u)
	if got := sess.Update("shijian")[0]; got.Text != "事件" {
		t.Fatal(got)
	}
	for range 5 {
		e.Commit(first)
	}
	if got := sess.Update("shijian")[0]; got.Text != "时间" {
		t.Fatal(got)
	}
	e.DeleteCandidate(first)
	if got := sess.Update("shijian")[0]; got.Text == "时间" {
		t.Fatal(got)
	}
	e.Commit(first)
	if u.DemotePenalty(first.Text) != 0 {
		t.Fatal("explicit re-selection did not undo demotion")
	}
}

func TestLearnedChineseCanOutrankEnglish(t *testing.T) {
	e := engine.New(loadTestModel(t), engine.DefaultOptions())
	u, _ := userdict.Open("")
	e.SetUserDict(u)
	target := byText(t, e.Decode("my"), "没有")
	for range 5 {
		e.Commit(target)
	}
	c := e.Decode("my")
	if len(c) < 2 || c[0].Text != "没有" || c[1].Text != "my" {
		t.Fatal(c[:min(len(c), 3)])
	}
	if got := e.Decode("github")[0].Text; got != "GitHub" {
		t.Fatal(got)
	}
	u.AddCustomPhrase("shi'jian", "世鉴")
	if got := e.Decode("shijian")[0].Text; got != "世鉴" {
		t.Fatal(got)
	}
}

func TestIndexPreservesHeadAndDemotions(t *testing.T) {
	m := loadTestModel(t)
	o := engine.DefaultOptions()
	e := engine.New(m, o)
	o.InitialsFallback = false
	base := engine.New(m, o)
	for _, in := range []string{"sh", "zh", "ch", "zg", "bzd", "xtsrf", "shi", "nihao"} {
		a, b := base.Decode(in), e.Decode(in)
		if len(b) > o.MaxCandidates || len(b) < min(len(a), engine.RerankLimit) {
			t.Fatalf("%s invalid size %d", in, len(b))
		}
		seen := map[string]bool{}
		for i, c := range b {
			if i < min(len(a), engine.RerankLimit) && c.Text != a[i].Text {
				t.Fatalf("%s changed at %d", in, i)
			}
			if seen[c.Text] {
				t.Fatalf("duplicate %s", c.Text)
			}
			seen[c.Text] = true
		}
	}
	list := e.Decode("sh")
	sh := byText(t, list, "上海")
	if list[0].Text != "是" || !sh.IndexFallback {
		t.Fatalf("unexpected sh: %v / %v", list[0], sh)
	}
	u, _ := userdict.Open("")
	e.SetUserDict(u)
	e.DeleteCandidate(sh)
	if slices.ContainsFunc(e.Decode("sh"), func(c engine.Candidate) bool { return c.Text == "上海" && c.IndexFallback }) {
		t.Fatal("secondary index resurrected demoted candidate")
	}
}

func TestLegacyPreferenceFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"entries":[{"py":"shi'jian","text":"事件","count":6,"last":1200000000}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	u, err := userdict.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := u.LookupByPinyin("shi'jian")
	if len(got) != 1 || got[0].Count != 6 || got[0].Boost > 0.01 {
		t.Fatalf("legacy count or decay: %v", got)
	}
}
