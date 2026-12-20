package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Hardware encoder probing, HandBrake style: a candidate is only used
// after a real test encode succeeds on this machine (encoder present in
// the build AND hardware/driver actually working), otherwise export
// falls back to libx264. Embedded builds: Windows/Linux carry
// nvenc/qsv/amf/vaapi encoders, macOS carries h264_videotoolbox.

func hardwareCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"h264_videotoolbox"}
	case "windows":
		return []string{"h264_nvenc", "h264_qsv", "h264_amf"}
	case "linux":
		return []string{"h264_nvenc", "h264_qsv", "h264_vaapi", "h264_amf"}
	}
	return nil
}

var (
	encoderProbeOnce   sync.Once
	encoderProbeResult string
)

// ProbeHardwareEncoder returns the first hardware H.264 encoder that
// passes a test encode, or "" when none works. Result is cached for
// the process. SALACUT_ENCODER forces a specific encoder (or libx264).
func ProbeHardwareEncoder() string {
	if forced := os.Getenv("SALACUT_ENCODER"); forced != "" {
		if forced == "libx264" {
			return ""
		}
		return forced
	}
	encoderProbeOnce.Do(func() {
		ffmpeg, err := FFmpegPath()
		if err != nil {
			return
		}
		for _, enc := range hardwareCandidates() {
			if testEncode(ffmpeg, enc) {
				encoderProbeResult = enc
				return
			}
		}
	})
	return encoderProbeResult
}

// ResolveEncoder turns the UI choice ("auto"/"software") into the
// encoder to plan with.
func ResolveEncoder(choice string) string {
	if choice == "software" {
		return "libx264"
	}
	if hw := ProbeHardwareEncoder(); hw != "" {
		return hw
	}
	return "libx264"
}

func testEncode(ffmpeg, encoder string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := []string{"-nostats", "-v", "error"}
	if encoder == "h264_vaapi" {
		args = append(args, "-vaapi_device", "/dev/dri/renderD128")
	}
	args = append(args, "-f", "lavfi", "-i", "testsrc=size=320x240:rate=30:duration=0.2")
	if encoder == "h264_vaapi" {
		args = append(args, "-vf", "format=nv12,hwupload")
	}
	args = append(args, encoderArgs(encoder, "veryfast")...)
	args = append(args, "-f", "null", "-")
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false
	}
	return !strings.Contains(string(out), "Error")
}
