package ipc

import (
	"slices"
	"testing"
	"time"
)

func TestContextRecordWindowAndExpiry(t *testing.T) {
	m := &Manager{}
	m.recordContextLocked([]uint32{0, 1, 7, 8, 9})
	if got := m.currentContextLocked(); !slices.Equal(got, []uint32{8, 9}) {
		t.Fatalf("context window = %v, want [8 9]", got)
	}
	m.contextStamp = time.Now().Add(-contextTTL - time.Second)
	if got := m.currentContextLocked(); len(got) != 0 {
		t.Fatalf("expired context = %v, want empty", got)
	}
	if len(m.contextWords) != 0 {
		t.Fatal("expired context was not cleared")
	}
	m.recordContextLocked([]uint32{0, 1})
	if len(m.contextWords) != 0 {
		t.Fatal("invalid IDs must clear context")
	}
}
