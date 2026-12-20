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
	plan := BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 321, 241},
		ExportOptions{HasAudio: true, FPS: "30000/1001", FollowSourceFPS: true})
	joined := planArgsJoined(plan)
	for _, want := range []string{
		"-ss 0.000 -t 4.000 -i in.mp4", "asetpts=PTS-STARTPTS",
		"atempo=2.000,atempo=2.000", // 4x decomposed into <=2x stages
		"atempo=0.500,atempo=0.500", // 0.25x decomposed into >=0.5x stages
		"afade=t=in:st=0:d=0.500", "afade=t=out",
		"-f concat -safe 0", "-c copy",
		"-map [outa]", "-c:a aac",
		"crop=320:240:0:0", // odd crop rounded down to even for yuv420p
		// fps lock after the speed setpts, exact rational kept, both segs
		"setpts=PTS/4.000,fps=fps=30000/1001,settb=AVTB",
		"setpts=PTS/0.250,fps=fps=30000/1001,settb=AVTB",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("plan missing %q in %s", want, joined)
		}
	}
	if math.Abs(plan.OutputDuration-(1+8)) > 0.001 {
		t.Errorf("OutputDuration = %v, want 9", plan.OutputDuration)
	}
	if !strings.Contains(plan.Summary, "追随源帧率 29.97 fps") {
		t.Errorf("Summary = %q, want follow-source fps note", plan.Summary)
	}
}

func TestExportPlanFPSUnknownAndFixed(t *testing.T) {
	segs := []Segment{{ID: 1, Start: 0, End: 2, Speed: 2}}
	// Unknown source rate + follow: no fps filter, old behaviour, said so.
	plan := BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 160, 120},
		ExportOptions{FollowSourceFPS: true})
	if strings.Contains(strings.Join(plan.Args, " "), "fps=fps=") {
		t.Errorf("unknown fps should not add fps filter: %v", plan.Args)
	}
	if !strings.Contains(plan.Summary, "源帧率未知") {
		t.Errorf("Summary = %q, want unknown-fps note", plan.Summary)
	}
	// Fixed rate from options.
	plan = BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 160, 120},
		ExportOptions{FPS: "30"})
	if !strings.Contains(strings.Join(plan.Args, " "), "setpts=PTS/2.000,fps=fps=30,settb=AVTB") {
		t.Errorf("fixed fps filter missing: %v", plan.Args)
	}
	if !strings.Contains(plan.Summary, "输出帧率 30 fps") {
		t.Errorf("Summary = %q, want fixed fps note", plan.Summary)
	}
}

func TestParseFrameRate(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"30000/1001", 29.97003, true},
		{"30/1", 30, true},
		{"25", 25, true},
		{"0/0", 0, false},
		{"", 0, false},
		{"abc", 0, false},
	} {
		r, f, ok := parseFrameRate(tc.in)
		if ok != tc.ok || (ok && (r != tc.in || math.Abs(f-tc.want) > 0.001)) {
			t.Errorf("parseFrameRate(%q) = %q, %v, %v; want fps %v ok %v", tc.in, r, f, ok, tc.want, tc.ok)
		}
	}
}

// TestRealExport runs the actual ffmpeg pipeline on a generated clip with
// an audio track and verifies the output with ffprobe. The source uses a
// non-integer frame rate (30000/1001 ≈ 29.97) and one segment is sped up,
// so the test also proves export follows the source frame rate exactly
// instead of rounding it or letting the speed change drift it.
func TestRealExport(t *testing.T) {
	if !FFmpegAvailable() || !FFprobeAvailable() {
		t.Skip("no embedded ffmpeg and none on PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	ffmpegBin, err := FFmpegPath()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("using ffmpeg: %s (embedded=%v)", ffmpegBin, EmbeddedFFmpegAvailable())
	gen := exec.Command(ffmpegBin, "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=30000/1001:duration=3",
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
	if math.Abs(info.FPS-30000.0/1001) > 0.01 {
		t.Fatalf("ProbeMedia FPS = %v (%q), want ~29.97 (30000/1001)", info.FPS, info.FrameRate)
	}

	out := filepath.Join(dir, "out.mp4")
	segs := []Segment{
		{ID: 1, Start: 0.5, End: 2.5, Speed: 2, FadeIn: 0.2, FadeOut: 0.2},
		{ID: 2, Start: 0, End: 1, Speed: 1},
	}
	plan := BuildExportPlan(src, out, segs, CropRect{0, 0, 160, 120},
		ExportOptions{HasAudio: info.HasAudio, FPS: info.FrameRate, FollowSourceFPS: true})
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
	// The 2x segment must not change the output rate: still ~29.97, not
	// 30 (rounded) and not ~59.94 (speed-scaled).
	if math.Abs(got.FPS-30000.0/1001) > 0.05 {
		t.Errorf("output FPS = %v (%q), want ~29.97 following source", got.FPS, got.FrameRate)
	}
	t.Logf("real export ok: src %+v -> out %+v", info, got)
}

func TestRunExportCancel(t *testing.T) {
	if !FFmpegAvailable() {
		t.Skip("no embedded ffmpeg and none on PATH")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: ffmpeg must not run to completion
	plan := BuildExportPlan("nonexistent.mp4", filepath.Join(t.TempDir(), "o.mp4"),
		[]Segment{{ID: 1, Start: 0, End: 1, Speed: 1}}, CropRect{0, 0, 160, 120}, ExportOptions{})
	if err := RunExport(ctx, plan, nil); err == nil {
		t.Error("cancelled export returned nil error")
	}
}

func planArgsJoined(plan ExportPlan) string {
	var parts []string
	for _, st := range plan.Steps {
		parts = append(parts, strings.Join(st.Args, " "))
	}
	return strings.Join(parts, " && ")
}

func TestStreamCopyPlan(t *testing.T) {
	segs := []Segment{{ID: 1, Start: 20, End: 50, Speed: 1}}
	opts := ExportOptions{HasAudio: true, FPS: "30/1", FollowSourceFPS: true,
		SourceWidth: 1920, SourceHeight: 1080, VideoCodec: "h264", AudioCodec: "aac"}
	plan := BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 1920, 1080}, opts)
	if plan.Mode != "copy" {
		t.Fatalf("Mode = %q, want copy (%s)", plan.Mode, plan.Summary)
	}
	joined := planArgsJoined(plan)
	for _, want := range []string{"-ss 20.000 -t 30.000 -i in.mp4", "-c copy"} {
		if !strings.Contains(joined, want) {
			t.Errorf("copy plan missing %q in %s", want, joined)
		}
	}
	if plan.Fallback == nil || plan.Fallback.Mode != "encode" {
		t.Errorf("copy plan should carry encode fallback")
	}
	// Precise mode forces re-encode with input seek + veryfast preset.
	opts.Mode = "precise"
	plan = BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 1920, 1080}, opts)
	if plan.Mode != "encode" {
		t.Fatalf("precise Mode = %q", plan.Mode)
	}
	joined = planArgsJoined(plan)
	for _, want := range []string{"-ss 20.000 -t 30.000 -i in.mp4", "-preset veryfast"} {
		if !strings.Contains(joined, want) {
			t.Errorf("precise plan missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, "crop=") {
		t.Errorf("full-frame crop filter should be skipped: %s", joined)
	}
	// Crop makes copy ineligible; fast mode explains why.
	opts.Mode = "fast"
	plan = BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{420, 0, 1080, 1080}, opts)
	if plan.Mode != "encode" || !strings.Contains(plan.Summary, "快速模式不可用") {
		t.Errorf("crop fast plan = %q %q", plan.Mode, plan.Summary)
	}
	// Multi-segment: parallel steps + concat.
	segs = []Segment{{ID: 1, Start: 0, End: 5, Speed: 1}, {ID: 2, Start: 10, End: 15, Speed: 1}}
	opts.Mode = "auto"
	plan = BuildExportPlan("in.mp4", "out.mp4", segs, CropRect{0, 0, 1920, 1080}, opts)
	if plan.ConcatSegments != 2 || len(plan.Steps) != 3 || !plan.Steps[0].Parallel || !plan.Steps[1].Parallel {
		t.Errorf("multi plan steps = %+v", plan.Steps)
	}
}

// Multi-segment stream copy: parallel segment copies + concat demuxer.
func TestRealExportMultiSegmentCopy(t *testing.T) {
	if !FFmpegAvailable() || !FFprobeAvailable() {
		t.Skip("no embedded ffmpeg and none on PATH")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mp4")
	ffmpegBin, _ := FFmpegPath()
	gen := exec.Command(ffmpegBin, "-y", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=30:duration=6",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=6",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate: %v\n%s", err, out)
	}
	info, err := ProbeMedia(src)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mp4")
	segs := []Segment{{ID: 1, Start: 0, End: 2, Speed: 1}, {ID: 2, Start: 4, End: 6, Speed: 1}}
	plan := BuildExportPlan(src, out, segs, CropRect{0, 0, 320, 240}, ExportOptions{
		HasAudio: true, SourceWidth: 320, SourceHeight: 240,
		VideoCodec: info.VideoCodec, AudioCodec: info.AudioCodec})
	if plan.Mode != "copy" {
		t.Fatalf("Mode=%q want copy", plan.Mode)
	}
	var lastFrac float64
	if err := RunExport(context.Background(), plan, func(f float64) { lastFrac = f }); err != nil {
		t.Fatal(err)
	}
	if lastFrac != 1 {
		t.Errorf("progress=%v want 1", lastFrac)
	}
	got, err := ProbeMedia(out)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got.Duration-4) > 0.4 || !got.HasAudio {
		t.Errorf("out=%+v want ~4s with audio", got)
	}
	t.Logf("multi copy ok: %+v; hardware encoder probe=%q", got, ProbeHardwareEncoder())
}
