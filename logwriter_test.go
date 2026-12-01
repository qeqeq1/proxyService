package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingWriterRotates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	writer, err := newRotatingWriter(path, 512, 2)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", 100) + "\n"
	for i := 0; i < 30; i++ {
		if _, err := writer.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	writer.Close()

	stat, err := os.Stat(path)
	if err != nil {
		t.Fatalf("main log missing: %v", err)
	}
	if stat.Size() > 512 {
		t.Fatalf("main log size = %d, should have rotated", stat.Size())
	}

	files := listLogFiles(path)
	if len(files) == 0 {
		t.Fatal("expected rotated files")
	}
	if len(files) > 2 {
		t.Fatalf("rotated files = %d, want at most 2", len(files))
	}
}
