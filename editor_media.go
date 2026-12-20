package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Source state helpers. Before a file is opened these hold the demo values
// from model.go; openFile replaces them with ffprobe's real numbers.

func (e *editor) srcW() int {
	if w := e.sourceWidth.Get(); w > 0 {
		return w
	}
	return DefaultSourceWidth
}

func (e *editor) srcH() int {
	if h := e.sourceHeight.Get(); h > 0 {
		return h
	}
	return DefaultSourceHeight
}

func (e *editor) srcDur() float64 {
	if d := e.sourceDuration.Get(); d > 0 {
		return d
	}
	return DefaultSourceDuration
}

func (e *editor) hasSource() bool { return e.sourcePath.Get() != "" }

// seekTo moves the playhead and, when a real file is loaded, the player.
func (e *editor) seekTo(sec float64) {
	sec = maxF(0, minF(e.srcDur(), sec))
	e.playhead.Set(sec)
	if e.hasSource() && e.videoRef != nil {
		e.videoRef.Seek(time.Duration(sec * float64(time.Second)))
	}
}

// playSegment plays the selected segment from its start.
func (e *editor) playSegment() {
	e.seekTo(e.sel().Start)
	e.playing.Set(true)
	if !e.hasSource() {
		e.tick()
	}
}

// openFile shows the system picker, then probes the chosen file with
// ffprobe off the UI goroutine.
func (e *editor) openFile() {
	e.cx.PickFiles(core.PickFilesOptions{
		Types:     []string{"video/*", ".mp4", ".mov", ".mkv", ".webm", ".avi", ".m4v", ".ts"},
		TypesName: "视频文件",
		Title:     "打开视频",
		Button:    "打开",
	}, func(files []core.File, err error) {
		if err != nil {
			e.status.Set("打开文件失败：" + err.Error())
			return
		}
		if len(files) == 0 {
			return // user cancelled
		}
		f := files[0]
		if f.Path == "" {
			e.status.Set("这个平台拿不到所选文件的本地路径，无法预览/导出（桌面版可用）")
			return
		}
		e.playing.Set(false)
		e.sourcePath.Set(f.Path)
		e.sourceName.Set(f.Name)
		e.probed.Set(false)
		e.sourceFrameRate.Set("")
		e.sourceFPS.Set(0)
		e.status.Set("已打开 " + f.Name + "，正在用 ffprobe 探测时长/分辨率…")
		go func(path, name string) {
			info, perr := ProbeMedia(path)
			e.cx.Post(func() {
				if e.sourcePath.Get() != path {
					return // a newer file was opened meanwhile
				}
				if perr != nil {
					// Keep the file loaded for preview; OnLoad will fill in
					// duration/size. Export still needs ffmpeg, and without
					// a probe we cannot know about the audio track.
					e.hasAudio.Set(false)
					if !FFprobeAvailable() {
						e.status.Set("已打开 " + name + "，但未检测到 ffprobe，时长/分辨率暂用播放器信息；此构建未内嵌 FFmpeg，导出前请把 ffmpeg/ffprobe 加入 PATH")
					} else {
						e.status.Set("已打开 " + name + "，ffprobe 探测失败（" + perr.Error() + "），时长/分辨率暂用播放器信息，音频轨未知")
					}
					return
				}
				e.applySourceInfo(info)
				audio := "无音轨"
				if info.HasAudio {
					audio = "含音轨"
				}
				fps := "帧率未知"
				if info.FPS > 0 {
					fps = formatFPS(info.FPS) + " fps"
				}
				e.status.Set(fmt.Sprintf("已打开 %s · %d×%d · %s · %s · %s", name, info.Width, info.Height, fmtClock(info.Duration), fps, audio))
			})
		}(f.Path, f.Name)
	})
}

// applySourceInfo adopts probed (or player-reported) dimensions: segments
// reset to one full-length segment and the crop to the full frame, because
// the demo segments/crop rarely fit a real file.
func (e *editor) applySourceInfo(info MediaInfo) {
	if info.Width > 0 {
		e.sourceWidth.Set(info.Width)
	}
	if info.Height > 0 {
		e.sourceHeight.Set(info.Height)
	}
	if info.Duration > 0 {
		e.sourceDuration.Set(info.Duration)
	}
	e.hasAudio.Set(info.HasAudio)
	e.sourceVideoCodec.Set(info.VideoCodec)
	e.sourceAudioCodec.Set(info.AudioCodec)
	e.sourceFrameRate.Set(info.FrameRate)
	e.sourceFPS.Set(info.FPS)
	e.probed.Set(true)
	dur := e.srcDur()
	e.segments.Set([]Segment{{ID: 1, Start: 0, End: dur, Speed: 1}})
	e.selected.Set(1)
	e.crop.Set(CropRect{0, 0, e.srcW(), e.srcH()})
	e.ratio.Set("原画面比例")
	e.playhead.Set(0)
}

// defaultOutputPath is 原名_salacut.mp4 beside the source file.
func (e *editor) defaultOutputPath() string {
	src := e.sourcePath.Get()
	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	return filepath.Join(filepath.Dir(src), base+"_salacut.mp4")
}

// startExport validates, asks where to save (system dialog; falls back to
// the default path beside the source when the platform has no dialog),
// then runs ffmpeg asynchronously with progress and cancellation.
func (e *editor) startExport() {
	if e.exporting.Get() {
		return
	}
	if !e.hasSource() {
		e.status.Set("请先点「打开视频」选择要剪辑的文件，再导出")
		return
	}
	if !FFmpegAvailable() {
		e.status.Set(FFmpegMissingHint)
		return
	}
	if len(e.segments.Get()) == 0 {
		e.status.Set("没有可导出的片段")
		return
	}
	def := e.defaultOutputPath()
	e.cx.ChooseSaveDestination(core.SaveOptions{
		Name:  filepath.Base(def),
		Start: filepath.Dir(def),
	}, func(path string, err error) {
		if err != nil {
			// No save dialog on this platform: write beside the source
			// and say so in the status line.
			e.status.Set("保存对话框不可用（" + err.Error() + "），将导出到源文件同目录：" + def)
			e.runExport(def)
			return
		}
		if path == "" {
			e.status.Set("已取消选择保存位置，未导出")
			return
		}
		e.runExport(path)
	})
}

func (e *editor) runExport(output string) {
	plan := BuildExportPlan(e.sourcePath.Get(), output, e.segments.Get(),
		clampCrop(e.crop.Get(), e.srcW(), e.srcH()), e.exportOptions())
	ctx, cancel := context.WithCancel(context.Background())
	e.exportCancel = cancel
	e.exporting.Set(true)
	e.exportPct.Set(0)
	e.status.Set("正在导出到 " + output + " …")
	lastPct := -1
	go func() {
		err := RunExport(ctx, plan, func(frac float64) {
			pct := int(frac * 100)
			if pct == lastPct {
				return
			}
			lastPct = pct
			e.cx.Post(func() { e.exportPct.Set(frac) })
		})
		e.cx.Post(func() {
			e.exporting.Set(false)
			e.exportCancel = nil
			switch {
			case err == nil:
				e.exportPct.Set(1)
				e.status.Set(fmt.Sprintf("导出完成：%s（%s）", output, plan.Summary))
			case errors.Is(err, context.Canceled):
				os.Remove(output) // drop the partial file
				e.status.Set("导出已取消，半成品文件已删除")
			default:
				os.Remove(output)
				e.status.Set(err.Error())
			}
		})
	}()
}

func (e *editor) cancelExport() {
	if e.exportCancel != nil {
		e.exportCancel()
		e.status.Set("正在取消导出…")
	}
}

// previewFrame is the picture inside the black stage: the real player once
// a file is open, the gradient stand-in before that. The crop overlay is
// layered on top either way (visible on the crop page).
func (e *editor) previewFrame() core.Node {
	aspect := float32(16.0 / 9.0)
	if e.srcH() > 0 {
		aspect = float32(e.srcW()) / float32(e.srcH())
	}
	frame := core.Style{Width: core.Pct(72), AspectRatio: aspect, Overflow: core.Hidden}
	if !e.hasSource() {
		frame.Gradients = []core.Gradient{core.LinearGradient(180, thumbA, thumbB, thumbC, thumbD)}
		return core.View{Style: frame, Children: []core.Node{e.cropOverlay()}}
	}
	return core.View{Style: frame, Children: []core.Node{
		core.Video{
			Source:     e.sourcePath.Get(),
			PausedFunc: func() bool { return !e.playing.Get() },
			RateFunc:   func() float32 { return float32(e.sel().Speed) },
			ResizeMode: core.Contain,
			Ref:        e.videoRef,
			Style:      core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)},
			OnLoad: func(info core.VideoInfo) {
				// ffprobe is authoritative; the player only fills gaps
				// (e.g. ffprobe missing) and then resets segments/crop.
				if e.probed.Get() {
					return
				}
				mi := MediaInfo{Width: int(info.Size.Width), Height: int(info.Size.Height),
					Duration: info.Duration.Seconds(), HasAudio: e.hasAudio.Get()}
				if mi.Duration > 0 {
					e.applySourceInfo(mi)
					e.probed.Set(false) // still unprobed: audio track unknown
					e.status.Set(fmt.Sprintf("已打开 %s · %d×%d · %s（播放器信息，ffprobe 未确认音轨）",
						e.sourceName.Get(), e.srcW(), e.srcH(), fmtClock(e.srcDur())))
				}
			},
			OnProgress: func(pos, _ time.Duration) {
				sec := pos.Seconds()
				if e.playing.Get() && sec >= e.sel().End {
					e.playing.Set(false)
					e.seekTo(e.sel().End)
					return
				}
				e.playhead.Set(maxF(0, minF(e.srcDur(), sec)))
			},
			OnEnd: func() { e.playing.Set(false) },
			OnError: func(err error) {
				e.playing.Set(false)
				e.status.Set("预览播放失败（平台播放器可能不支持该编码）：" + err.Error() + "；导出仍可尝试")
			},
		},
		e.cropOverlay(),
	}}
}
