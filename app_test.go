package main

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestRootRendersAndSwitchesPage(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Idiom(core.IdiomDesktop), nsgotest.Size(1280, 820))
	if !app.Exists("text:快速剪辑") {
		t.Fatal("top bar title missing")
	}
	if !app.Exists("text:片段 2") {
		t.Fatal("segment list missing")
	}
	app.Press("text:画面裁剪")
	if !app.Exists("text:选区比例") {
		t.Fatal("crop panel did not appear")
	}
	if !app.Exists("text:精确坐标") {
		t.Fatal("crop coordinates missing")
	}
	app.Press("text:剪辑")
	if !app.Exists("text:新增片段") {
		t.Fatal("timeline did not return")
	}
	app.Press("text:选项")
	if !app.Exists("text:输出帧率") {
		t.Fatal("options panel missing output frame rate")
	}
	if !app.Exists("text:源帧率") {
		t.Fatal("options panel missing source frame rate")
	}
	if !app.Exists("text:导出模式") {
		t.Fatal("options panel missing export mode")
	}
}

func TestExportPlan(t *testing.T) {
	plan := BuildExportPlan("in.mp4", "out.mp4", defaultSegments(),
		CropRect{X: 1380, Y: 120, W: 1080, H: 1920}, ExportOptions{})
	joined := planArgsJoined(plan)
	for _, want := range []string{"-ss 71.000 -t 33.300 -i in.mp4", "crop=1080:1920:1380:120",
		"transpose=1", "setpts=PTS/1.500", "-f concat", "-map [outv]"} {
		if !strings.Contains(joined, want) {
			t.Errorf("plan missing %q in %s", want, joined)
		}
	}
}
