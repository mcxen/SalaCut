package main

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportPlanWithAudio(t *testing.T) {
	segs := []Segment{
		{ID: 1, Start: 0, End: 4, Speed: 4, FadeIn: 0.5, FadeOut: 0.5},
		{ID: 2, Start: 5, End: 7, Speed: 0.25},
	}
	plan := BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 321, 241}, false, true)
	joined := strings.Join(plan.Args, " ")
	for _, want := range []string{
		"atrim=start=0.000:end=4.000", "asetpts=PTS-STARTPTS",
		"atempo=2.000,atempo=2.000", // 4x decomposed into <=2x stages
		"atempo=0.500,atempo=0.500", // 0.25x decomposed into >=0.5x stages
		"afade=t=in:st=0:d=0.500", "afade=t=out",
		"[v0][a0][v1][a1]concat=n=2:v=1:a=1[outv][outa]",
		"-map [outa]", "-c:a aac",
		"crop=320:240:0:0", // odd crop rounded down to even for yuv420p
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("plan missing %q in %s", want, joined)
		}
	}
	if math.Abs(plan.OutputDuration-(1+8)) > 0.001 {
		t.Errorf("OutputDuration = %v, want 9", plan.OutputDuration)
	}
}

// TestRealExport runs the actual ffmpeg pipeline on a generated clip with
// an audio track and verifies the output with ffprobe.
func TestRealExport(t *testing.T) {
	if !FFmpegAvailable() || !FFprobeAvailable() {
		t.Skip("ffmpeg/ffprobe not on PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	gen := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=30:duration=3",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate test video: %v\n%s", err, out)
	}
	info, err := ProbeMedia(src)
	if err != nil {
		t.Fatalf("ProbeMedia: %v", err)
	}
	if info.Width != 320 || info.Height != 240 || !info.HasAudio || math.Abs(info.Duration-3) > 0.3 {
		t.Fatalf("ProbeMedia = %+v, want 320x240 ~3s with audio", info)
	}

	out := filepath.Join(dir, "out.mp4")
	segs := []Segment{
		{ID: 1, Start: 0.5, End: 2.5, Speed: 2, FadeIn: 0.2, FadeOut: 0.2},
		{ID: 2, Start: 0, End: 1, Speed: 1},
	}
	plan := BuildExportPlan(src, out, segs, CropRect{0, 0, 160, 120}, false, info.HasAudio)
	var lastFrac float64
	if err := RunExport(context.Background(), plan, func(f float64) { lastFrac = f }); err != nil {
		t.Fatalf("RunExport: %v", err)
	}
	if lastFrac != 1 {
		t.Errorf("final progress = %v, want 1", lastFrac)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("output missing: %v", err)
	}
	got, err := ProbeMedia(out)
	if err != nil {
		t.Fatalf("probe output: %v", err)
	}
	// 2s at 2x + 1s at 1x = 2s, cropped to 160x120, audio kept.
	if got.Width != 160 || got.Height != 120 || !got.HasAudio || math.Abs(got.Duration-2) > 0.35 {
		t.Errorf("output = %+v, want 160x120 ~2s with audio", got)
	}
	t.Logf("real export ok: src %+v -> out %+v", info, got)
}

func TestRunExportCancel(t *testing.T) {
	if !FFmpegAvailable() {
		t.Skip("ffmpeg not on PATH")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: ffmpeg must not run to completion
	plan := BuildExportPlan("nonexistent.mp4", filepath.Join(t.TempDir(), "o.mp4"),
		[]Segment{{ID: 1, Start: 0, End: 1, Speed: 1}}, CropRect{0, 0, 160, 120}, false, false)
	if err := RunExport(ctx, plan, nil); err == nil {
		t.Error("cancelled export returned nil error")
	}
}
