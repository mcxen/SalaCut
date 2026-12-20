package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Export performance design, following LosslessCut / HandBrake practice:
//   - Pure cuts (no crop/rotate/mirror/speed/fade/fps change, MP4-safe
//     codecs) use stream copy (-c copy): no decode/encode at all, the
//     only path that is routinely 10-100x faster. Start points snap to
//     the nearest keyframe at or before the requested time.
//   - Re-encodes seek on the input side (-ss/-t before -i) per segment
//     instead of decoding from the start with trim filters; accurate
//     seek (ffmpeg default) keeps frame-exact starts when transcoding.
//   - Multi-segment exports encode/copy segments in parallel (bounded)
//     to temp files, then concat-demuxer copy into the output.
//   - Hardware encoders are probed with a real test encode and used
//     when available, with libx264 fallback (see encoder.go).

// ExportStep is one ffmpeg invocation in a plan. Args may contain the
// placeholder {{TMP}} for the plan's temp directory.
type ExportStep struct {
	Args []string
	// Weight is this step's share of total progress (output seconds).
	Weight float64
	// Parallel steps may run concurrently with other parallel steps.
	Parallel bool
}

// streamCopyEligible reports whether the export can be a lossless
// stream copy, and if not, why not (for the summary/UI).
func streamCopyEligible(output string, segs []Segment, crop CropRect, opts ExportOptions) (bool, string) {
	if opts.Mode == "precise" {
		return false, "精确模式"
	}
	if opts.Mirror {
		return false, "水平镜像需重编码"
	}
	if opts.FPS != "" && !opts.FollowSourceFPS {
		return false, "改帧率需重编码"
	}
	if opts.SourceWidth <= 0 || opts.SourceHeight <= 0 {
		return false, "源尺寸未知"
	}
	if crop.X != 0 || crop.Y != 0 || crop.W != opts.SourceWidth || crop.H != opts.SourceHeight {
		return false, "裁剪需重编码"
	}
	for _, s := range segs {
		if s.Speed != 1 && s.Speed != 0 {
			return false, "变速需重编码"
		}
		if s.Rotation != 0 {
			return false, "旋转需重编码"
		}
		if s.FadeIn > 0 || s.FadeOut > 0 {
			return false, "淡入淡出需重编码"
		}
	}
	switch strings.ToLower(opts.VideoCodec) {
	case "h264", "hevc", "mpeg4", "av1":
	default:
		return false, "源视频编码 " + opts.VideoCodec + " 不适合 MP4 直拷"
	}
	if opts.HasAudio {
		switch strings.ToLower(opts.AudioCodec) {
		case "aac", "mp3", "alac":
		default:
			return false, "源音频编码 " + opts.AudioCodec + " 不适合 MP4 直拷"
		}
	}
	switch strings.ToLower(filepath.Ext(output)) {
	case ".mp4", ".mov", ".m4v":
	default:
		return false, "输出容器不支持直拷"
	}
	return true, ""
}

func isFullFrame(crop CropRect, opts ExportOptions) bool {
	return opts.SourceWidth > 0 && crop.X == 0 && crop.Y == 0 &&
		crop.W == opts.SourceWidth && crop.H == opts.SourceHeight
}

// encoderArgs returns codec arguments for the resolved encoder.
// preset is the x264-style speed/quality choice from options.
func encoderArgs(encoder, preset string) []string {
	switch encoder {
	case "h264_videotoolbox":
		return []string{"-c:v", encoder, "-q:v", "60", "-pix_fmt", "yuv420p"}
	case "h264_nvenc":
		return []string{"-c:v", encoder, "-preset", "p5", "-cq", "23", "-b:v", "0", "-pix_fmt", "yuv420p"}
	case "h264_qsv":
		return []string{"-c:v", encoder, "-preset", "veryfast", "-global_quality", "23", "-pix_fmt", "nv12"}
	case "h264_amf":
		return []string{"-c:v", encoder, "-quality", "balanced", "-rc", "cqp",
			"-qp_i", "23", "-qp_p", "23", "-pix_fmt", "yuv420p"}
	case "h264_vaapi":
		return []string{"-c:v", encoder, "-qp", "23"}
	default: // libx264
		crf := "23"
		if preset == "medium" {
			crf = "20"
		}
		if preset == "" {
			preset = "veryfast"
		}
		return []string{"-c:v", "libx264", "-preset", preset, "-crf", crf, "-pix_fmt", "yuv420p"}
	}
}

func buildPlan(input, output string, segs []Segment, crop CropRect, opts ExportOptions, allowCopy bool) ExportPlan {
	fps, fpsValue, fpsOK := parseFrameRate(opts.FPS)
	if !fpsOK {
		fps = ""
	}
	encoder := opts.Encoder
	if encoder == "" || encoder == "auto" {
		encoder = "libx264"
	}
	preset := opts.Preset
	if preset == "" {
		preset = "veryfast"
	}

	copyOK, copyWhy := streamCopyEligible(output, segs, crop, opts)
	useCopy := allowCopy && copyOK

	var steps []ExportStep
	segOut := func(i int) string {
		if len(segs) == 1 {
			return output
		}
		return fmt.Sprintf("{{TMP}}/seg%d.mp4", i)
	}

	for i, s := range segs {
		dur := s.Duration()
		var args []string
		if useCopy {
			// Input-side seek + stream copy (LosslessCut style). Start
			// snaps to the keyframe at/before s.Start.
			args = []string{"-y", "-ss", fmt.Sprintf("%.3f", s.Start),
				"-t", fmt.Sprintf("%.3f", dur), "-i", input,
				"-map", "0:v:0"}
			if opts.HasAudio {
				args = append(args, "-map", "0:a:0")
			}
			args = append(args, "-c", "copy", "-avoid_negative_ts", "make_zero",
				segOut(i))
		} else {
			args = []string{"-y"}
			if encoder == "h264_vaapi" {
				args = append(args, "-vaapi_device", "/dev/dri/renderD128")
			}
			// Input-side seek: jump to the segment instead of decoding
			// everything before it. Accurate seek keeps the exact
			// start frame when transcoding.
			args = append(args, "-ss", fmt.Sprintf("%.3f", s.Start),
				"-t", fmt.Sprintf("%.3f", dur), "-i", input)

			chain := []string{"setpts=PTS-STARTPTS"}
			if !isFullFrame(crop, opts) && crop.W > 0 && crop.H > 0 {
				ec := evenCrop(crop)
				chain = append(chain, fmt.Sprintf("crop=%d:%d:%d:%d", ec.W, ec.H, ec.X, ec.Y))
			}
			switch s.Rotation {
			case 90:
				chain = append(chain, "transpose=1")
			case 180:
				chain = append(chain, "hflip", "vflip")
			case 270:
				chain = append(chain, "transpose=2")
			}
			if opts.Mirror {
				chain = append(chain, "hflip")
			}
			if s.Speed > 0 && s.Speed != 1 {
				chain = append(chain, fmt.Sprintf("setpts=PTS/%.3f", s.Speed))
			}
			// fps lock only when it changes something: fixed rate, or
			// speed change would drift the effective rate. Following
			// the source rate at 1x needs no filter.
			if fps != "" && (!opts.FollowSourceFPS || (s.Speed > 0 && s.Speed != 1)) {
				chain = append(chain, "fps=fps="+fps, "settb=AVTB")
			}
			if s.FadeIn > 0 {
				chain = append(chain, fmt.Sprintf("fade=t=in:st=0:d=%.3f", s.FadeIn))
			}
			if s.FadeOut > 0 {
				st := maxF(0, s.OutputDuration()-s.FadeOut)
				chain = append(chain, fmt.Sprintf("fade=t=out:st=%.3f:d=%.3f", st, s.FadeOut))
			}
			if encoder == "h264_vaapi" {
				chain = append(chain, "format=nv12", "hwupload")
			}
			filters := []string{fmt.Sprintf("[0:v]%s[outv]", strings.Join(chain, ","))}
			if opts.HasAudio {
				achain := []string{"asetpts=PTS-STARTPTS"}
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
				filters = append(filters, fmt.Sprintf("[0:a]%s[outa]", strings.Join(achain, ",")))
			}
			args = append(args, "-filter_complex", strings.Join(filters, ";"),
				"-map", "[outv]")
			if opts.HasAudio {
				args = append(args, "-map", "[outa]")
			}
			args = append(args, encoderArgs(encoder, preset)...)
			if opts.HasAudio {
				args = append(args, "-c:a", "aac", "-b:a", "192k")
			}
			args = append(args, segOut(i))
		}
		steps = append(steps, ExportStep{Args: args, Weight: s.OutputDuration(), Parallel: len(segs) > 1})
	}

	if len(segs) > 1 {
		steps = append(steps, ExportStep{
			Args: []string{"-y", "-f", "concat", "-safe", "0",
				"-i", "{{TMP}}/concat.txt", "-c", "copy",
				output},
			Weight: 0.5,
		})
	}

	mode := "encode"
	summary := fmt.Sprintf("%d 个片段 · 总输出时长 %s", len(segs), fmtClock(totalOutput(segs)))
	if useCopy {
		mode = "copy"
		summary += " · 无损快速导出（stream copy，起点对齐关键帧）"
	} else {
		summary += " · 重编码 " + encoder
		if encoder == "libx264" {
			summary += " " + preset
		}
		if opts.Mode == "fast" && !copyOK {
			summary += "（快速模式不可用：" + copyWhy + "）"
		}
	}
	switch {
	case fps != "" && opts.FollowSourceFPS:
		summary += fmt.Sprintf(" · 追随源帧率 %s fps", formatFPS(fpsValue))
	case fps != "":
		summary += fmt.Sprintf(" · 输出帧率 %s fps", formatFPS(fpsValue))
	case opts.FollowSourceFPS:
		summary += " · 源帧率未知，未锁定输出帧率"
	}

	plan := ExportPlan{
		Steps:          steps,
		Summary:        summary,
		OutputDuration: totalOutput(segs),
		Mode:           mode,
		Encoder:        encoder,
		ConcatSegments: 0,
	}
	if len(segs) > 1 {
		plan.ConcatSegments = len(segs)
	}
	if len(steps) > 0 {
		plan.Args = steps[0].Args
	}
	// Fallbacks: stream copy -> precise re-encode; hardware -> libx264.
	if useCopy {
		fb := buildPlan(input, output, segs, crop, opts, false)
		plan.Fallback = &fb
	} else if encoder != "libx264" {
		softOpts := opts
		softOpts.Encoder = "libx264"
		fb := buildPlan(input, output, segs, crop, softOpts, false)
		plan.Fallback = &fb
	}
	return plan
}

// BuildExportPlan turns the UI state into an export plan (see the
// performance notes at the top of this file).
func BuildExportPlan(input, output string, segs []Segment, crop CropRect, opts ExportOptions) ExportPlan {
	return buildPlan(input, output, segs, crop, opts, true)
}
