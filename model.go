package main

import "fmt"

// Segment is one kept range of the source video. Times are seconds.
type Segment struct {
	ID       int
	Start    float64
	End      float64
	Speed    float64
	FadeIn   float64
	FadeOut  float64
	Rotation int // degrees clockwise: 0, 90, 180, 270
}

func (s Segment) Duration() float64 { return s.End - s.Start }

// OutputDuration is the segment's length after speed is applied.
func (s Segment) OutputDuration() float64 {
	if s.Speed <= 0 {
		return s.Duration()
	}
	return s.Duration() / s.Speed
}

// CropRect is the selected source-pixel rectangle.
type CropRect struct{ X, Y, W, H int }

// Demo source shown before the user opens a file. Once a file is opened,
// ffprobe replaces these with the real width/height/duration (editor state
// in app.go); the constants only seed the initial UI.
const (
	DefaultSourceWidth    = 3840
	DefaultSourceHeight   = 2160
	DefaultSourceDuration = 222.0 // 03:42.000
	DefaultSourceName     = "未打开视频"
)

// clampCrop keeps a crop rect inside a width×height source.
func clampCrop(c CropRect, width, height int) CropRect {
	if c.W > width {
		c.W = width
	}
	if c.H > height {
		c.H = height
	}
	if c.W < 16 {
		c.W = min(16, width)
	}
	if c.H < 16 {
		c.H = min(16, height)
	}
	c.X = clampInt(c.X, 0, width-c.W)
	c.Y = clampInt(c.Y, 0, height-c.H)
	return c
}

func defaultSegments() []Segment {
	return []Segment{
		{ID: 1, Start: 17.8, End: 53.3, Speed: 1},
		{ID: 2, Start: 71.0, End: 104.3, Speed: 1.5, FadeIn: 0.5, FadeOut: 1, Rotation: 90},
		{ID: 3, Start: 137.6, End: 186.5, Speed: 1},
	}
}

// fmtClock renders mm:ss.mmm, matching the reference UI.
func fmtClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	m := int(sec) / 60
	s := sec - float64(m*60)
	return fmt.Sprintf("%02d:%06.3f", m, s)
}

// fmtShort renders m:ss.mmm for segment rows.
func fmtShort(sec float64) string {
	m := int(sec) / 60
	s := sec - float64(m*60)
	return fmt.Sprintf("%d:%06.3f", m, s)
}

func totalOutput(segs []Segment) float64 {
	t := 0.0
	for _, s := range segs {
		t += s.OutputDuration()
	}
	return t
}
