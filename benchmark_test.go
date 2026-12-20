package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// BenchmarkExportScenarios is a manual benchmark, gated by
// SALACUT_BENCH=1. It generates a 1080p30 60s source once (in
// SALACUT_BENCH_DIR or the test temp dir) and times two export
// scenarios through the real plan+RunExport path:
//
//	A pure cut 20-50s, full frame (stream-copy eligible)
//	B crop 1080x1080 + 1.5x speed, 20-50s (re-encode)
//
// Run before/after optimisation changes and compare the logged times.
func TestBenchmarkExportScenarios(t *testing.T) {
	if os.Getenv("SALACUT_BENCH") != "1" {
		t.Skip("set SALACUT_BENCH=1 to run the export benchmark")
	}
	ffmpegBin, err := FFmpegPath()
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("SALACUT_BENCH_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "bench-1080p60s.mp4")
	if _, err := os.Stat(src); err != nil {
		gen := exec.Command(ffmpegBin, "-y",
			"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30:duration=60",
			"-f", "lavfi", "-i", "sine=frequency=440:duration=60",
			"-c:v", "libx264", "-preset", "ultrafast", "-crf", "28",
			"-g", "60", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", src)
		if out, err := gen.CombinedOutput(); err != nil {
			t.Fatalf("generate bench source: %v\n%s", err, out)
		}
	}
	info, err := ProbeMedia(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("source: %dx%d %.1fs %s/%s fps=%s ffmpeg=%s embedded=%v",
		info.Width, info.Height, info.Duration, info.VideoCodec, info.AudioCodec,
		info.FrameRate, ffmpegBin, EmbeddedFFmpegAvailable())

	scenarios := []struct {
		name string
		segs []Segment
		crop CropRect
	}{
		{"A-pure-cut", []Segment{{ID: 1, Start: 20, End: 50, Speed: 1}},
			CropRect{0, 0, 1920, 1080}},
		{"B-crop-speed", []Segment{{ID: 1, Start: 20, End: 50, Speed: 1.5}},
			CropRect{420, 0, 1080, 1080}},
	}
	for _, sc := range scenarios {
		out := filepath.Join(dir, "bench-out-"+sc.name+".mp4")
		plan := BuildExportPlan(src, out, sc.segs, sc.crop, ExportOptions{
			HasAudio: info.HasAudio, FPS: info.FrameRate, FollowSourceFPS: true,
			SourceWidth: info.Width, SourceHeight: info.Height,
			VideoCodec: info.VideoCodec, AudioCodec: info.AudioCodec,
		})
		start := time.Now()
		if err := RunExport(context.Background(), plan, nil); err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		elapsed := time.Since(start)
		got, err := ProbeMedia(out)
		if err != nil {
			t.Fatalf("%s probe: %v", sc.name, err)
		}
		fi, _ := os.Stat(out)
		t.Logf("BENCH %s: %.3fs plan=%q out=%dx%d %.2fs %s %.1fMiB",
			sc.name, elapsed.Seconds(), plan.Summary, got.Width, got.Height,
			got.Duration, got.VideoCodec, float64(fi.Size())/1048576)
	}
}
