//go:build !(windows && amd64) && !(darwin && arm64) && !(linux && amd64)

package main

import "embed"

// No embedded FFmpeg for this platform (web, other arch): resolveTool
// falls back to ffmpeg/ffprobe on PATH.
var embeddedFFmpegFS embed.FS

const embeddedFFmpegDir = ""
