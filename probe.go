package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
)

// MediaInfo is what ffprobe reports about the opened source file.
type MediaInfo struct {
	Width    int
	Height   int
	Duration float64 // seconds
	HasAudio bool
}

type probeOutput struct {
	Streams []struct {
		CodecType string `json:"codec_type"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Duration  string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

// ProbeMedia runs ffprobe on path. It blocks; call it off the UI goroutine.
func ProbeMedia(path string) (MediaInfo, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return MediaInfo{}, fmt.Errorf("未检测到 ffprobe")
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
			}
			if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > info.Duration {
				info.Duration = d
			}
		case "audio":
			info.HasAudio = true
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

// FFprobeAvailable reports whether ffprobe is on PATH.
func FFprobeAvailable() bool {
	_, err := exec.LookPath("ffprobe")
	return err == nil
}
