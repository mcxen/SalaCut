package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// EmbeddedFFmpegVersion is the pinned FFmpeg release embedded by release
// builds (see THIRD_PARTY_NOTICES.md and tools/fetch-ffmpeg). The binaries
// are GPLv3 builds with libx264; they run as separate processes, never
// linked into SalaCut.
const EmbeddedFFmpegVersion = "8.1.2"

// embeddedFFmpegFS / embeddedFFmpegDir are defined per platform in
// ffmpeg_embed_<os>_<arch>.go (empty on platforms without an embedded
// build, e.g. web). The directory holds ffmpeg.gz / ffprobe.gz (gzip of
// the static binary) plus LICENSE.txt, fetched at build time; a fresh
// checkout only has placeholder.txt there and everything falls back to
// ffmpeg/ffprobe on PATH.

func embeddedToolGzip(tool string) ([]byte, bool) {
	if embeddedFFmpegDir == "" {
		return nil, false
	}
	data, err := embeddedFFmpegFS.ReadFile(embeddedFFmpegDir + "/" + tool + ".gz")
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// EmbeddedFFmpegAvailable reports whether this build carries embedded
// ffmpeg+ffprobe binaries (release builds do; dev builds without the
// fetch step do not).
func EmbeddedFFmpegAvailable() bool {
	_, okFFmpeg := embeddedToolGzip("ffmpeg")
	_, okFFprobe := embeddedToolGzip("ffprobe")
	return okFFmpeg && okFFprobe
}

func toolEnvOverride(tool string) string {
	if tool == "ffmpeg" {
		return os.Getenv("SALACUT_FFMPEG_PATH")
	}
	return os.Getenv("SALACUT_FFPROBE_PATH")
}

// resolveTool returns the executable to run for "ffmpeg" or "ffprobe":
// explicit env override first, then the embedded binary (extracted to the
// user cache dir on first use), then PATH.
func resolveTool(tool string) (string, error) {
	if override := toolEnvOverride(tool); override != "" {
		return override, nil
	}
	if gz, ok := embeddedToolGzip(tool); ok {
		path, err := extractEmbeddedTool(tool, gz)
		if err == nil {
			return path, nil
		}
		// Extraction failed (e.g. cache dir not writable): fall through
		// to PATH rather than giving up entirely.
		if path, lookErr := exec.LookPath(tool); lookErr == nil {
			return path, nil
		}
		return "", fmt.Errorf("内嵌 %s 解压失败：%w", tool, err)
	}
	if path, err := exec.LookPath(tool); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("%s", FFmpegMissingHint)
}

func toolAvailable(tool string) bool {
	if toolEnvOverride(tool) != "" {
		return true
	}
	if _, ok := embeddedToolGzip(tool); ok {
		return true
	}
	_, err := exec.LookPath(tool)
	return err == nil
}

// FFmpegPath resolves the ffmpeg executable (embedded preferred).
func FFmpegPath() (string, error) { return resolveTool("ffmpeg") }

// FFprobePath resolves the ffprobe executable (embedded preferred).
func FFprobePath() (string, error) { return resolveTool("ffprobe") }

var extractMu sync.Mutex

// extractEmbeddedTool gunzips an embedded binary into
// <cache>/SalaCut/ffmpeg/<version>-<gz hash prefix>/<tool>[.exe] and
// returns its path. The directory name pins the exact embedded bytes, a
// sidecar .sha256 verifies the extracted file on reuse, and writes go
// through a temp file + rename so concurrent processes never see a
// partial binary.
func extractEmbeddedTool(tool string, gz []byte) (string, error) {
	extractMu.Lock()
	defer extractMu.Unlock()

	gzHash := sha256.Sum256(gz)
	cacheRoot := os.Getenv("SALACUT_FFMPEG_CACHE_DIR")
	if cacheRoot == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		cacheRoot = filepath.Join(userCache, "SalaCut", "ffmpeg")
	}
	dir := filepath.Join(cacheRoot,
		EmbeddedFFmpegVersion+"-"+hex.EncodeToString(gzHash[:])[:12])
	name := tool
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dest := filepath.Join(dir, name)
	sidecar := dest + ".sha256"

	if sum, err := os.ReadFile(sidecar); err == nil {
		if got, err := fileSHA256(dest); err == nil &&
			strings.TrimSpace(string(sum)) == got {
			return dest, nil
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	extractEmbeddedLicense(dir)

	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), zr); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(tmpName, dest); err != nil {
		// Another process may have extracted first (on Windows the
		// destination can also be a running executable). Reuse it if
		// it verifies against the bytes we just decompressed.
		if got, ferr := fileSHA256(dest); ferr == nil && got == sum {
			writeSidecar(sidecar, sum)
			return dest, nil
		}
		return "", err
	}
	writeSidecar(sidecar, sum)
	return dest, nil
}

func writeSidecar(path, sum string) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sum+"\n"), 0o644); err == nil {
		os.Rename(tmp, path)
	}
}

// extractEmbeddedLicense drops the GPLv3 text shipped with the embedded
// binaries next to them, best effort.
func extractEmbeddedLicense(dir string) {
	if embeddedFFmpegDir == "" {
		return
	}
	data, err := embeddedFFmpegFS.ReadFile(embeddedFFmpegDir + "/LICENSE.txt")
	if err != nil || len(data) == 0 {
		return
	}
	dest := filepath.Join(dir, "LICENSE.txt")
	if _, err := os.Stat(dest); err == nil {
		return
	}
	os.WriteFile(dest, data, 0o644)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
