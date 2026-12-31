package pinyin

import "testing"

func TestExpandFuzzy(t *testing.T) {
	cfg := CommonFuzzyConfig()
	vars := ExpandFuzzy("si", cfg)
	found := false
	for _, v := range vars {
		if v.Syllable == "shi" && v.Penalty < 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected 'shi' in fuzzy expansion of 'si', got %+v", vars)
	}

	// Exact match must be first with penalty 0
	if vars[0].Syllable != "si" || vars[0].Penalty != 0 {
		t.Fatalf("expected exact match first, got %+v", vars[0])
	}

	// Combined initial + final fuzzy: "zen" -> "zheng"
	vars2 := ExpandFuzzy("zen", cfg)
	foundZheng := false
	for _, v := range vars2 {
		if v.Syllable == "zheng" {
			foundZheng = true
		}
	}
	if !foundZheng {
		t.Fatalf("expected 'zheng' in fuzzy expansion of 'zen', got %+v", vars2)
	}
}
