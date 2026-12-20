package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// MediaInfo is what ffprobe reports about the opened source file.
type MediaInfo struct {
	Width    int
	Height   int
	Duration float64 // seconds
	HasAudio bool
	// VideoCodec / AudioCodec are ffprobe codec names ("h264", "aac"),
	// used to decide whether stream-copy export is container-safe.
	VideoCodec string
	AudioCodec string
	// FrameRate is the source frame rate as ffprobe's rational string
	// (e.g. "30000/1001"), kept unrounded so export can lock to exactly
	// the source rate. Empty when ffprobe reports none.
	FrameRate string
	// FPS is FrameRate as a float (e.g. 29.97), 0 when unknown.
	FPS float64
}

// parseFrameRate parses an ffprobe rational ("30000/1001") or plain
// number ("30"). It returns the rational string to hand back to ffmpeg
// and its float value; ok is false for empty/zero/garbage input.
func parseFrameRate(s string) (rational string, fps float64, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0, false
	}
	if num, den, found := strings.Cut(s, "/"); found {
		n, err1 := strconv.ParseFloat(strings.TrimSpace(num), 64)
		d, err2 := strconv.ParseFloat(strings.TrimSpace(den), 64)
		if err1 != nil || err2 != nil || n <= 0 || d <= 0 {
			return "", 0, false
		}
		fps = n / d
		if fps <= 0 || fps > 1000 {
			return "", 0, false
		}
		return s, fps, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 || f > 1000 {
		return "", 0, false
	}
	return s, f, true
}

// formatFPS renders a frame rate for display: "29.97", "30".
func formatFPS(fps float64) string {
	if fps <= 0 {
		return "未知"
	}
	s := strconv.FormatFloat(fps, 'f', 2, 64)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

type probeOutput struct {
	Streams []struct {
		CodecType    string `json:"codec_type"`
		CodecName    string `json:"codec_name"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		Duration     string `json:"duration"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

// ProbeMedia runs ffprobe on path. It blocks; call it off the UI goroutine.
func ProbeMedia(path string) (MediaInfo, error) {
	ffprobe, err := FFprobePath()
	if err != nil {
		return MediaInfo{}, err
	}
	cmd := exec.Command(ffprobe, "-v", "error", "-show_streams", "-show_format", "-of", "json", path)
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return MediaInfo{}, fmt.Errorf("ffprobe 探测失败：%w", err)
	}
	var p probeOutput
	if err := json.Unmarshal(out, &p); err != nil {
		return MediaInfo{}, fmt.Errorf("ffprobe 输出无法解析：%w", err)
	}
	var info MediaInfo
	for _, s := range p.Streams {
		switch s.CodecType {
		case "video":
			if info.Width == 0 {
				info.Width, info.Height = s.Width, s.Height
				info.VideoCodec = s.CodecName
				// avg_frame_rate is the real rate; r_frame_rate is the
				// container's nominal rate and can be wildly off (e.g.
				// 90000/1), so it is only a fallback.
				if r, f, ok := parseFrameRate(s.AvgFrameRate); ok {
					info.FrameRate, info.FPS = r, f
				} else if r, f, ok := parseFrameRate(s.RFrameRate); ok {
					info.FrameRate, info.FPS = r, f
				}
			}
			if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > info.Duration {
				info.Duration = d
			}
		case "audio":
			info.HasAudio = true
			if info.AudioCodec == "" {
				info.AudioCodec = s.CodecName
			}
		}
	}
	if d, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil && d > 0 {
		info.Duration = d
	}
	if info.Width == 0 || info.Duration <= 0 {
		return info, fmt.Errorf("未在文件中找到可用的视频轨")
	}
	return info, nil
}

// FFprobeAvailable reports whether ffprobe is usable: embedded in this
// build, or found on PATH.
func FFprobeAvailable() bool { return toolAvailable("ffprobe") }
