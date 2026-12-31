package engine_test

import (
	"testing"

	"github.com/11ximi/lite-ime/internal/engine"
	"github.com/11ximi/lite-ime/internal/model"
)

func modelWordID(t *testing.T, m *model.Model, py, word string) uint32 {
	t.Helper()
	for _, p := range m.LookupPinyin(py, 50, nil) {
		if m.Word(p.WordID) == word {
			return p.WordID
		}
	}
	t.Fatalf("missing word ID for %s (%s)", word, py)
	return 0
}

func TestLimitedContextDisambiguates(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	sess := eng.NewSession()
	id := modelWordID(t, m, "ping'mu", "屏幕")
	cold := sess.Update("xianshi")
	if len(cold) == 0 || cold[0].Text == "显示" {
		t.Fatalf("fixture already disambiguated without context: %v", cold[:min(len(cold), 3)])
	}
	ctx := sess.UpdateWithContext("xianshi", nil, []uint32{id})
	if len(ctx) == 0 || ctx[0].Text != "显示" {
		t.Fatalf("context 屏幕 should prefer 显示, got %v", ctx[:min(len(ctx), 3)])
	}
	if got := sess.Update("xianshi"); len(got) == 0 || got[0].Text != cold[0].Text {
		t.Fatalf("cache leaked context: %v", got[:min(len(got), 3)])
	}
	// In-composition prefix keeps priority; external context is ignored while a
	// partial selection exists in the active composition.
	prefix := [][]uint32{{modelWordID(t, m, "xian", "现")}}
	pref := sess.UpdateWithContext("xianshi", prefix, []uint32{id})
	if len(pref) == 0 {
		t.Fatal("prefix result empty")
	}
}

func TestContextRequiresMargin(t *testing.T) {
	m := loadTestModel(t)
	eng := engine.New(m, engine.DefaultOptions())
	sess := eng.NewSession()
	idToday := modelWordID(t, m, "jin'tian", "今天")
	idWeather := modelWordID(t, m, "tian'qi", "天气")
	got := sess.UpdateWithContext("youxian", nil, []uint32{idToday, idWeather})
	if len(got) == 0 || got[0].Text != "优先" {
		t.Fatalf("weak context must not flip 优先, got %v", got[:min(len(got), 3)])
	}
}
