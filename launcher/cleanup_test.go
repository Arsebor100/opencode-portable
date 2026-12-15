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
	stableExe := mkOld("OpenCodePortable-keep", false)
	// A session running >24h: root dir mtime is old, but a file inside is fresh.
	active := filepath.Join(tmp, "opencode-portable-active1")
	if err := os.MkdirAll(active, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(active, "session.db-wal"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(active, old, old); err != nil {
		t.Fatal(err)
	}
	// Idle but still-running instance: only the fresh heartbeat lock is new.
	locked := filepath.Join(tmp, "opencode-portable-locked1")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "launcher.active"), []byte("pid=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(locked, old, old); err != nil {
		t.Fatal(err)
	}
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
	if !exists(stableExe) {
		t.Errorf("stable keep exe folder was deleted: %s", stableExe)
	}
	if !exists(active) {
		t.Errorf("still-active temp folder was deleted: %s", active)
	}
	if !exists(locked) {
		t.Errorf("heartbeat-locked temp folder was deleted: %s", locked)
	}
}

// writeHomeCmdIfStale must replace an old blind-swap opencode-ars.cmd (one
// that moves .exe.new without verification) with the current safe content,
// and leave an already-current file untouched.
func TestWriteHomeCmdIfStale(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "opencode-ars.cmd")
	stale := "@echo off\r\nif exist \"%~dp0OpenCodePortable.exe.new\" move /y \"%~dp0OpenCodePortable.exe.new\" \"%~dp0OpenCodePortable.exe\" >nul 2>&1\r\n\"%~dp0OpenCodePortable.exe\" %*\r\n"
	if err := os.WriteFile(p, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	writeHomeCmdIfStale(dir)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != arsCmdContent {
		t.Errorf("stale cmd was not healed:\n%q", string(data))
	}
	// Idempotent: a second run keeps the same content.
	writeHomeCmdIfStale(dir)
	data2, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data2) != arsCmdContent {
		t.Errorf("cmd changed on second heal:\n%q", string(data2))
	}
}
