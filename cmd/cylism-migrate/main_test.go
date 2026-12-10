package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLatestTargetUsesHighestMigrationInImage(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"00002_second.sql", "00016_latest.sql", "00010_tenth.sql"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte("SELECT 1;"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target, err := latestTarget(directory)
	if err != nil || target != "00016" {
		t.Fatalf("target=%q err=%v", target, err)
	}
}

func TestLatestTargetRejectsEmptyMigrationDirectory(t *testing.T) {
	target, err := latestTarget(t.TempDir())
	if err == nil || target != "" {
		t.Fatalf("target=%q err=%v", target, err)
	}
}
