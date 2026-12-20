//go:build darwin && arm64

package main

import "embed"

//go:embed assets/ffmpeg/darwin_arm64/*
var embeddedFFmpegFS embed.FS

const embeddedFFmpegDir = "assets/ffmpeg/darwin_arm64"
