package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExpectedModelSHA(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := strings.Repeat("a", 64)
	if err := os.WriteFile(filepath.Join(root, modelCheckPath), []byte(sum+"  lite-ime-v10.lm\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := expectedModelSHA(root)
	if err != nil || got != sum {
		t.Fatalf("expectedModelSHA = %q, %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(root, modelCheckPath), []byte("short\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := expectedModelSHA(root); err == nil {
		t.Fatal("invalid checksum file should fail")
	}
}

func TestWithEnvRemovesEmptyKeys(t *testing.T) {
	env := withEnv([]string{"GOOS=windows", "PATH=/bin"}, map[string]string{"GOOS": "", "CGO_ENABLED": "0"})
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "GOOS=") || !strings.Contains(joined, "PATH=/bin") || !strings.Contains(joined, "CGO_ENABLED=0") {
		t.Fatalf("unexpected env: %v", env)
	}
}
