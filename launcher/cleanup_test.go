package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// cleanupStaleTemp must delete old unmarked temp dirs but never a run.ps1
// keep-mode exe folder (marked with opencode-portable.keep) or the stable
// opencode-portable-keep data folder.
func TestCleanupStaleTempKeepsMarkedAndStable(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TEMP", tmp)
	t.Setenv("TMP", tmp)

	old := time.Now().Add(-25 * time.Hour)
	mkOld := func(name string, marker bool) string {
		p := filepath.Join(tmp, name)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if marker {
			if err := os.WriteFile(filepath.Join(p, "opencode-portable.keep"), []byte("keep"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}

	marked := mkOld("OpenCodePortable-abc123", true)
	stale := mkOld("OpenCodePortable-def456", false)
	stable := mkOld("opencode-portable-keep", false)
	current := filepath.Join(tmp, "elsewhere")

	cleanupStaleTemp(current)

	if !exists(marked) {
		t.Errorf("marked keep exe folder was deleted: %s", marked)
	}
	if exists(stale) {
		t.Errorf("stale unmarked folder survived: %s", stale)
	}
	if !exists(stable) {
		t.Errorf("stable keep data folder was deleted: %s", stable)
	}
}
