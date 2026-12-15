package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Regression test for the external-audit finding that downloadResumable
// copied the response body only into the progress counter and never wrote
// it to the destination file (io.Copy(pw, ...) on an opened-but-unused f).
// The payload served here must land on disk byte-for-byte.
func TestDownloadResumableWritesFile(t *testing.T) {
	payload := make([]byte, 3*1024*1024+123)
	for i := range payload {
		payload[i] = byte(i % 251)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "OpenCodePortable.exe")
	if err := downloadResumable(srv.URL+"/OpenCodePortable.exe", dst, int64(len(payload))); err != nil {
		t.Fatalf("downloadResumable: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(payload) {
		t.Fatalf("downloaded size = %d, want %d", len(got), len(payload))
	}
	want := sha256.Sum256(payload)
	gotHash := sha256.Sum256(got)
	if hex.EncodeToString(gotHash[:]) != hex.EncodeToString(want[:]) {
		t.Fatalf("downloaded content hash mismatch")
	}
}
