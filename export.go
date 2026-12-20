package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// ExportPlan is an export job: one or more ffmpeg steps (see
// export_plan.go), a human summary, and an optional fallback plan used
// when stream copy or a hardware encoder fails at runtime.
type ExportPlan struct {
	// Args is the first step's arguments, for display ("输出配置").
	Args    []string
	Steps   []ExportStep
	Summary string
	// OutputDuration is the expected output length in seconds.
	OutputDuration float64
	// Mode is "copy" (stream copy) or "encode".
	Mode string
	// Encoder is the resolved video encoder ("libx264", "h264_nvenc", ...).
	Encoder string
	// ConcatSegments > 0 means Steps end with a concat-demuxer step
	// whose list file RunExport must write into the temp dir.
	ConcatSegments int
	Fallback       *ExportPlan
}

// atempoChain decomposes a speed factor into atempo stages. A single atempo
// only accepts 0.5–2.0 on older ffmpeg (0.5–100 on newer), so chain stages
// of at most 2× / at least 0.5× to stay compatible everywhere.
func atempoChain(speed float64) []string {
	var out []string
	for speed > 2.0 {
		out = append(out, "atempo=2.000")
		speed /= 2
	}
	for speed < 0.5 {
		out = append(out, "atempo=0.500")
		speed /= 0.5
	}
	out = append(out, fmt.Sprintf("atempo=%.3f", speed))
	return out
}

// evenCrop rounds crop width/height down to even numbers: libx264 with
// yuv420p rejects odd dimensions.
func evenCrop(c CropRect) CropRect {
	c.W &^= 1
	c.H &^= 1
	if c.W < 2 {
		c.W = 2
	}
	if c.H < 2 {
		c.H = 2
	}
	return c
}

// ExportOptions carries the non-segment export settings.
type ExportOptions struct {
	Mirror   bool
	HasAudio bool // from ffprobe; without an audio track concat is v=1:a=0
	// FPS locks every segment's output frame rate, as an ffmpeg rational
	// ("30000/1001") or plain number ("30"). Empty means no fps filter:
	// the source rate is unknown and the old behaviour is kept.
	FPS string
	// FollowSourceFPS marks FPS as the probed source rate (vs a fixed
	// rate picked in options), for the summary line.
	FollowSourceFPS bool
	// Source dimensions/codecs from ffprobe, for stream-copy eligibility.
	SourceWidth  int
	SourceHeight int
	VideoCodec   string
	AudioCodec   string
	// Mode: ""/"auto" (stream copy when eligible), "fast" (prefer
	// stream copy, explain when not), "precise" (always re-encode,
	// frame-exact starts).
	Mode string
	// Encoder is the resolved video encoder; ""/"auto" means libx264
	// here — hardware probing happens before planning (encoder.go).
	Encoder string
	// Preset is the x264 speed/quality preset ("veryfast" default,
	// "fast", "medium").
	Preset string
}

// FFmpegAvailable reports whether ffmpeg is usable: embedded in this
// build, or found on PATH.
func FFmpegAvailable() bool { return toolAvailable("ffmpeg") }

// FFmpegMissingHint is the status-line guidance when no ffmpeg is usable.
// Release builds embed FFmpeg, so this only shows in dev/web builds
// without one on PATH.
const FFmpegMissingHint = "未检测到 ffmpeg，无法导出。此构建未内嵌 FFmpeg，请把 ffmpeg/ffprobe 加入 PATH，或用 go run ./tools/fetch-ffmpeg 拉取内嵌版后重新构建"

// tailBuffer keeps the last bytes written, for error summaries.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > 8192 {
		b.buf = b.buf[len(b.buf)-8192:]
	}
	return len(p), nil
}

// lastLines returns up to n non-empty trailing lines, joined for display.
func (b *tailBuffer) lastLines(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(b.buf)), "\n")
	var kept []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			kept = append(kept, l)
		}
	}
	if len(kept) > n {
		kept = kept[len(kept)-n:]
	}
	return strings.Join(kept, " | ")
}

// RunExport executes the plan's steps, reporting aggregate progress as
// a 0-1 fraction (weighted by segment output duration). Parallel steps
// run with bounded concurrency; cancelling ctx kills every running
// ffmpeg. On failure of a stream-copy or hardware-encode plan, the
// fallback plan (precise / libx264) runs once instead.
func RunExport(ctx context.Context, plan ExportPlan, onProgress func(frac float64)) error {
	err := runPlan(ctx, plan, onProgress)
	if err != nil && plan.Fallback != nil && ctx.Err() == nil {
		if fbErr := runPlan(ctx, *plan.Fallback, onProgress); fbErr == nil {
			return nil
		} else {
			return fbErr
		}
	}
	return err
}

func runPlan(ctx context.Context, plan ExportPlan, onProgress func(frac float64)) error {
	ffmpeg, err := FFmpegPath()
	if err != nil {
		return err
	}
	steps := plan.Steps
	if len(steps) == 0 && len(plan.Args) > 0 {
		steps = []ExportStep{{Args: plan.Args, Weight: plan.OutputDuration}}
	}
	tmpDir, err := os.MkdirTemp("", "salacut-export-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	if plan.ConcatSegments > 0 {
		var list strings.Builder
		for i := 0; i < plan.ConcatSegments; i++ {
			fmt.Fprintf(&list, "file '%s'\n", filepath.Join(tmpDir, fmt.Sprintf("seg%d.mp4", i)))
		}
		if err := os.WriteFile(filepath.Join(tmpDir, "concat.txt"), []byte(list.String()), 0o644); err != nil {
			return err
		}
	}

	totalWeight := 0.0
	for _, st := range steps {
		totalWeight += st.Weight
	}
	if totalWeight <= 0 {
		totalWeight = 1
	}
	var mu sync.Mutex
	doneWeight := 0.0
	stepFrac := make([]float64, len(steps))
	report := func() {
		if onProgress == nil {
			return
		}
		mu.Lock()
		frac := doneWeight / totalWeight
		mu.Unlock()
		if frac > 1 {
			frac = 1
		}
		onProgress(frac)
	}

	// Parallel segment steps first (bounded), then sequential steps
	// (the concat). Encode jobs are capped lower: each x264 already
	// uses multiple threads.
	parallelLimit := 4
	if plan.Mode == "encode" {
		parallelLimit = 2
	}
	sem := make(chan struct{}, parallelLimit)
	var wg sync.WaitGroup
	errCh := make(chan error, len(steps))
	runStep := func(idx int, st ExportStep) {
		defer wg.Done()
		if st.Parallel {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		err := runFFmpegStep(ctx, ffmpeg, st, tmpDir, func(frac float64) {
			mu.Lock()
			delta := (frac - stepFrac[idx]) * st.Weight
			if delta > 0 {
				stepFrac[idx] = frac
				doneWeight += delta
			}
			mu.Unlock()
			report()
		})
		if err != nil {
			errCh <- err
			return
		}
		mu.Lock()
		if stepFrac[idx] < 1 {
			doneWeight += (1 - stepFrac[idx]) * st.Weight
			stepFrac[idx] = 1
		}
		mu.Unlock()
		report()
	}
	for i, st := range steps {
		if st.Parallel {
			wg.Add(1)
			go runStep(i, st)
		}
	}
	wg.Wait()
	select {
	case err := <-errCh:
		return err
	default:
	}
	for i, st := range steps {
		if st.Parallel {
			continue
		}
		wg.Add(1)
		runStep(i, st)
		wg.Wait()
		select {
		case err := <-errCh:
			return err
		default:
		}
	}
	if onProgress != nil {
		onProgress(1)
	}
	return nil
}

// runFFmpegStep runs one ffmpeg invocation with progress parsing.
func runFFmpegStep(ctx context.Context, ffmpeg string, step ExportStep, tmpDir string, onFrac func(float64)) error {
	args := make([]string, 0, len(step.Args)+2)
	args = append(args, "-nostats", "-progress", "pipe:1")
	for _, a := range step.Args {
		args = append(args, strings.ReplaceAll(a, "{{TMP}}", tmpDir))
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	hideConsole(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr := &tailBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动 ffmpeg：%w", err)
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		for _, key := range []string{"out_time_us=", "out_time_ms="} {
			if strings.HasPrefix(line, key) && step.Weight > 0 {
				if us, err := strconv.ParseFloat(strings.TrimPrefix(line, key), 64); err == nil {
					frac := us / 1e6 / step.Weight
					if frac > 1 {
						frac = 1
					}
					if frac >= 0 {
						onFrac(frac)
					}
				}
			}
		}
		if line == "progress=end" {
			onFrac(1)
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if tail := stderr.lastLines(2); tail != "" {
			return fmt.Errorf("ffmpeg 导出失败：%s", tail)
		}
		return fmt.Errorf("ffmpeg 导出失败：%w", err)
	}
	return nil
}
