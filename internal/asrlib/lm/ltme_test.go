package lm

import (
	"os"
	"testing"
)

func TestLoadLiteIMEModelIfPresent(t *testing.T) {
	const path = "/home/suyu/lite-ime/data/lite-ime-v4.lm"
	if _, err := os.Stat(path); err != nil {
		t.Skipf("lite-ime model not found at %s", path)
	}
	m, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	text, score := m.DecodePinyin([]string{"jin", "tian", "tian", "qi", "zhen", "hao"}, 32)
	if text != "今天天气真好" {
		t.Fatalf("DecodePinyin got %q (score=%.2f), want 今天天气真好", text, score)
	}
}
