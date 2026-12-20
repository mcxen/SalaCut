//go:build linux && amd64

package main

import "embed"

//go:embed assets/ffmpeg/linux_amd64/*
var embeddedFFmpegFS embed.FS

const embeddedFFmpegDir = "assets/ffmpeg/linux_amd64"
