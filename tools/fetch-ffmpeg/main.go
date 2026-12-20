// Command fetch-ffmpeg downloads the pinned static FFmpeg 8.1.2 builds
// SalaCut embeds, verifies SHA-256, and stages gzip-compressed
// ffmpeg/ffprobe binaries under assets/ffmpeg/<platform>/ for go:embed.
//
// Binaries are never committed; release CI runs this before building.
// Usage:
//
//	go run ./tools/fetch-ffmpeg                 # host platform
//	go run ./tools/fetch-ffmpeg -platform windows_amd64
//	go run ./tools/fetch-ffmpeg -platform all
//
// Providers (all GPLv3, libx264; see THIRD_PARTY_NOTICES.md):
//   - Windows x64: gyan.dev essentials build (GitHub mirror)
//   - macOS arm64: ffmpeg.martin-riedl.de release build
//   - Linux x64:   BtbN/FFmpeg-Builds month-end autobuild (kept 2 years)
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

type archive struct {
	url    string
	sha256 string
	// entries maps archive-internal path suffix -> staged name
	// ("ffmpeg", "ffprobe", "LICENSE.txt").
	entries map[string]string
}

type platformBuild struct {
	archives []archive
}

var builds = map[string]platformBuild{
	"windows_amd64": {archives: []archive{{
		url:    "https://github.com/GyanD/codexffmpeg/releases/download/8.1.2/ffmpeg-8.1.2-essentials_build.zip",
		sha256: "db580001caa24ac104c8cb856cd113a87b0a443f7bdf47d8c12b1d740584a2ec",
		entries: map[string]string{
			"bin/ffmpeg.exe":  "ffmpeg",
			"bin/ffprobe.exe": "ffprobe",
			"LICENSE":         "LICENSE.txt",
		},
	}}},
	"darwin_arm64": {archives: []archive{
		{
			url:     "https://ffmpeg.martin-riedl.de/download/macos/arm64/1783011502_8.1.2/ffmpeg.zip",
			sha256:  "ef1aa60006c7b77ce170c1608c08d8e4ba1c30c5746f2ac986ded932d0ac2c3c",
			entries: map[string]string{"ffmpeg": "ffmpeg"},
		},
		{
			url:     "https://ffmpeg.martin-riedl.de/download/macos/arm64/1783011502_8.1.2/ffprobe.zip",
			sha256:  "c39787f4af7a3932502d2d48db6f6feaaa836b48a73ef78c32cc3285df61dfaf",
			entries: map[string]string{"ffprobe": "ffprobe"},
		},
	}},
	"linux_amd64": {archives: []archive{{
		url:    "https://github.com/BtbN/FFmpeg-Builds/releases/download/autobuild-2026-06-30-13-34/ffmpeg-n8.1.2-21-gce3c09c101-linux64-gpl-8.1.tar.xz",
		sha256: "0ba73bbd93472c7622f6dec26d334c5e62e64d858d072490b2844320970456cd",
		entries: map[string]string{
			"bin/ffmpeg":  "ffmpeg",
			"bin/ffprobe": "ffprobe",
			"LICENSE.txt": "LICENSE.txt",
		},
	}}},
}

func main() {
	platform := flag.String("platform", "", "windows_amd64|darwin_arm64|linux_amd64|all (default: host)")
	flag.Parse()
	target := *platform
	if target == "" {
		target = runtime.GOOS + "_" + runtime.GOARCH
	}
	root, err := repoRoot()
	if err != nil {
		fatal(err)
	}
	var targets []string
	if target == "all" {
		for name := range builds {
			targets = append(targets, name)
		}
	} else {
		targets = []string{target}
	}
	for _, name := range targets {
		build, ok := builds[name]
		if !ok {
			fatal(fmt.Errorf("no pinned FFmpeg build for platform %q", name))
		}
		if err := fetchPlatform(root, name, build); err != nil {
			fatal(err)
		}
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "fetch-ffmpeg:", err)
	os.Exit(1)
}

// repoRoot finds the SalaCut module root from the working directory or
// the executable location (go run runs in the caller's cwd).
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if data, err := os.ReadFile(filepath.Join(dir, "nsgo.yaml")); err == nil &&
			strings.Contains(string(data), "name: SalaCut") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("run from inside the SalaCut repository")
		}
		dir = parent
	}
}

func fetchPlatform(root, platform string, build platformBuild) error {
	destDir := filepath.Join(root, "assets", "ffmpeg", platform)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	staged := map[string]bool{}
	for _, arc := range build.archives {
		data, err := download(arc.url)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, arc.sha256) {
			return fmt.Errorf("SHA256 mismatch for %s\n  pinned: %s\n  got:    %s", arc.url, arc.sha256, got)
		}
		fmt.Printf("%s: %s (%.1f MiB, sha256 verified)\n", platform, arc.url, float64(len(data))/1048576)
		found, err := extractArchive(data, arc, destDir)
		if err != nil {
			return err
		}
		for name := range found {
			staged[name] = true
		}
	}
	if !staged["LICENSE.txt"] {
		// macOS archives ship no licence file; stage the committed
		// GPLv3 text (byte-identical to the Windows/Linux archives').
		data, err := os.ReadFile(filepath.Join(root, "third_party", "FFmpeg-GPLv3.txt"))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(destDir, "LICENSE.txt"), data, 0o644); err != nil {
			return err
		}
	}
	for _, required := range []string{"ffmpeg", "ffprobe"} {
		if !staged[required] {
			return fmt.Errorf("%s: %s not found in pinned archives", platform, required)
		}
	}
	return nil
}

func download(url string) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func extractArchive(data []byte, arc archive, destDir string) (map[string]bool, error) {
	found := map[string]bool{}
	stage := func(name string, content []byte) error {
		found[name] = true
		if name == "LICENSE.txt" {
			return os.WriteFile(filepath.Join(destDir, name), content, 0o644)
		}
		var buf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		zw.Header.ModTime = time.Time{}
		zw.Header.Name = name
		if _, err := zw.Write(content); err != nil {
			return err
		}
		if err := zw.Close(); err != nil {
			return err
		}
		dest := filepath.Join(destDir, name+".gz")
		if err := os.WriteFile(dest, buf.Bytes(), 0o644); err != nil {
			return err
		}
		fmt.Printf("  staged %s: %.1f MiB binary -> %.1f MiB gz\n",
			name, float64(len(content))/1048576, float64(buf.Len())/1048576)
		return nil
	}
	match := func(path string) (string, bool) {
		path = strings.ReplaceAll(path, "\\", "/")
		for suffix, name := range arc.entries {
			if path == suffix || strings.HasSuffix(path, "/"+suffix) {
				return name, true
			}
		}
		return "", false
	}

	if strings.HasSuffix(arc.url, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return found, err
		}
		for _, f := range zr.File {
			name, ok := match(f.Name)
			if !ok || f.FileInfo().IsDir() {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return found, err
			}
			content, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return found, err
			}
			if err := stage(name, content); err != nil {
				return found, err
			}
		}
		return found, nil
	}
	// .tar.xz
	xr, err := xz.NewReader(bytes.NewReader(data))
	if err != nil {
		return found, err
	}
	tr := tar.NewReader(xr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return found, err
		}
		name, ok := match(hdr.Name)
		if !ok || hdr.Typeflag != tar.TypeReg {
			continue
		}
		content, err := io.ReadAll(tr)
		if err != nil {
			return found, err
		}
		if err := stage(name, content); err != nil {
			return found, err
		}
	}
	return found, nil
}
