//go:build windows && amd64

package main

import "embed"

//go:embed assets/ffmpeg/windows_amd64/*
var embeddedFFmpegFS embed.FS

const embeddedFFmpegDir = "assets/ffmpeg/windows_amd64"
