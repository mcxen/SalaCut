package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Extraction is exercised with a fake binary so it runs in dev builds
// without the real embedded FFmpeg.
func TestExtractEmbeddedTool(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("SALACUT_FFMPEG_CACHE_DIR", cache)
	payload := []byte("#!/bin/sh\necho fake ffmpeg\n")
	gz := gzipBytes(t, payload)

	path, err := extractEmbeddedTool("ffmpeg", gz)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, cache) {
		t.Errorf("extracted to %s, want under %s", path, cache)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, payload) {
		t.Errorf("extracted bytes = %q, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode()&0o100 == 0 {
		t.Errorf("extracted file not executable: %v %v", info, err)
	}
	// Second call reuses the verified extraction.
	path2, err := extractEmbeddedTool("ffmpeg", gz)
	if err != nil || path2 != path {
		t.Errorf("reuse = %s, %v; want %s", path2, err, path)
	}
	// Corruption is detected via the sidecar hash and repaired.
	if err := os.WriteFile(path, []byte("corrupt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := extractEmbeddedTool("ffmpeg", gz); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if !bytes.Equal(got, payload) {
		t.Errorf("after corruption repair bytes = %q", got)
	}
	// No temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp") {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}

func TestEmbeddedAvailabilityConsistent(t *testing.T) {
	// In dev builds without fetched binaries this is false and PATH
	// fallback applies; in release builds true. Either way the two
	// tools must agree and resolution must not error when available.
	if EmbeddedFFmpegAvailable() {
		for _, tool := range []string{"ffmpeg", "ffprobe"} {
			if _, ok := embeddedToolGzip(tool); !ok {
				t.Errorf("embedded %s missing", tool)
			}
		}
	}
	if FFmpegAvailable() {
		if _, err := FFmpegPath(); err != nil {
			t.Errorf("FFmpegPath: %v", err)
		}
	}
}
