package main

import (
	"bufio"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

// ExportPlan is one ffmpeg invocation: a trim/crop/rotate/speed/fade
// filtergraph per segment (video, plus audio when the source has a track),
// joined with concat.
type ExportPlan struct {
	Args    []string
	Summary string
	// OutputDuration is the expected output length in seconds, used to turn
	// ffmpeg progress timestamps into a fraction.
	OutputDuration float64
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

// BuildExportPlan turns the UI state into ffmpeg arguments. hasAudio comes
// from ffprobe on the source; without an audio track the concat is v=1:a=0.
func BuildExportPlan(input, output string, segs []Segment, crop CropRect, mirror, hasAudio bool) ExportPlan {
	crop = evenCrop(crop)
	var filters []string
	var labels []string
	for i, s := range segs {
		chain := []string{
			fmt.Sprintf("trim=start=%.3f:end=%.3f", s.Start, s.End),
			"setpts=PTS-STARTPTS",
		}
		if crop.W > 0 && crop.H > 0 {
			chain = append(chain, fmt.Sprintf("crop=%d:%d:%d:%d", crop.W, crop.H, crop.X, crop.Y))
		}
		switch s.Rotation {
		case 90:
			chain = append(chain, "transpose=1")
		case 180:
			chain = append(chain, "hflip", "vflip")
		case 270:
			chain = append(chain, "transpose=2")
		}
		if mirror {
			chain = append(chain, "hflip")
		}
		if s.Speed > 0 && s.Speed != 1 {
			chain = append(chain, fmt.Sprintf("setpts=PTS/%.3f", s.Speed))
		}
		if s.FadeIn > 0 {
			chain = append(chain, fmt.Sprintf("fade=t=in:st=0:d=%.3f", s.FadeIn))
		}
		if s.FadeOut > 0 {
			st := maxF(0, s.OutputDuration()-s.FadeOut)
			chain = append(chain, fmt.Sprintf("fade=t=out:st=%.3f:d=%.3f", st, s.FadeOut))
		}
		vlabel := fmt.Sprintf("v%d", i)
		filters = append(filters, fmt.Sprintf("[0:v]%s[%s]", strings.Join(chain, ","), vlabel))
		labels = append(labels, "["+vlabel+"]")

		if hasAudio {
			achain := []string{
				fmt.Sprintf("atrim=start=%.3f:end=%.3f", s.Start, s.End),
				"asetpts=PTS-STARTPTS",
			}
			if s.Speed > 0 && s.Speed != 1 {
				achain = append(achain, atempoChain(s.Speed)...)
			}
			if s.FadeIn > 0 {
				achain = append(achain, fmt.Sprintf("afade=t=in:st=0:d=%.3f", s.FadeIn))
			}
			if s.FadeOut > 0 {
				st := maxF(0, s.OutputDuration()-s.FadeOut)
				achain = append(achain, fmt.Sprintf("afade=t=out:st=%.3f:d=%.3f", st, s.FadeOut))
			}
			alabel := fmt.Sprintf("a%d", i)
			filters = append(filters, fmt.Sprintf("[0:a]%s[%s]", strings.Join(achain, ","), alabel))
			labels = append(labels, "["+alabel+"]")
		}
	}
	audio := 0
	if hasAudio {
		audio = 1
	}
	filters = append(filters, fmt.Sprintf("%sconcat=n=%d:v=1:a=%d[outv]%s",
		strings.Join(labels, ""), len(segs), audio, map[bool]string{true: "[outa]", false: ""}[hasAudio]))
	args := []string{"-y", "-i", input, "-filter_complex", strings.Join(filters, ";"),
		"-map", "[outv]"}
	if hasAudio {
		args = append(args, "-map", "[outa]")
	}
	args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p")
	if hasAudio {
		args = append(args, "-c:a", "aac", "-b:a", "192k")
	}
	args = append(args, output)
	return ExportPlan{
		Args:           args,
		Summary:        fmt.Sprintf("%d 个片段 · 总输出时长 %s", len(segs), fmtClock(totalOutput(segs))),
		OutputDuration: totalOutput(segs),
	}
}

// FFmpegAvailable reports whether ffmpeg is on PATH.
func FFmpegAvailable() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// FFmpegMissingHint is the status-line guidance when ffmpeg is absent.
const FFmpegMissingHint = "未检测到 ffmpeg，无法导出。Windows 上请安装 ffmpeg（winget install Gyan.FFmpeg，或从 ffmpeg.org 下载）并把 ffmpeg.exe 所在目录加入 PATH，然后重启 SalaCut"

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

// RunExport runs the plan's ffmpeg invocation, reporting progress as a
// 0–1 fraction via onProgress (may be nil; called from this goroutine).
// Cancelling ctx kills ffmpeg; the returned error then wraps ctx.Err().
func RunExport(ctx context.Context, plan ExportPlan, onProgress func(frac float64)) error {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return fmt.Errorf("%s", FFmpegMissingHint)
	}
	// -progress pipe:1 makes ffmpeg print key=value progress blocks on
	// stdout; -nostats keeps stderr to real messages for the error tail.
	args := append([]string{"-nostats", "-progress", "pipe:1"}, plan.Args...)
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
		// out_time_us / out_time_ms are both microseconds in ffmpeg's
		// progress output (the _ms name is a long-standing misnomer).
		for _, key := range []string{"out_time_us=", "out_time_ms="} {
			if strings.HasPrefix(line, key) && plan.OutputDuration > 0 && onProgress != nil {
				if us, err := strconv.ParseFloat(strings.TrimPrefix(line, key), 64); err == nil {
					frac := us / 1e6 / plan.OutputDuration
					if frac > 1 {
						frac = 1
					}
					if frac >= 0 {
						onProgress(frac)
					}
				}
			}
		}
		if line == "progress=end" && onProgress != nil {
			onProgress(1)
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
