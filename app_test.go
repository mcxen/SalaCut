package main

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestRootRendersAndSwitchesPage(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Idiom(core.IdiomDesktop))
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
}

func TestExportPlan(t *testing.T) {
	plan := BuildExportPlan("in.mp4", "out.mp4", defaultSegments(),
		CropRect{X: 1380, Y: 120, W: 1080, H: 1920}, false, false)
	joined := strings.Join(plan.Args, " ")
	for _, want := range []string{"trim=start=71.000:end=104.300", "crop=1080:1920:1380:120",
		"transpose=1", "setpts=PTS/1.500", "concat=n=3:v=1:a=0", "-map [outv]"} {
		if !strings.Contains(joined, want) {
			t.Errorf("plan missing %q in %s", want, joined)
		}
	}
}
