// SalaCut is a quick video-trimming desktop app built with NSGo native
// components. macOS 26+ gets Liquid Glass on the toolbar surfaces
// (core.Style.GlassEffect); Windows 11 gets a Mica system backdrop
// (nsgo.WindowMaterial(core.WindowMaterialMica)); other platforms fall back
// to a translucent blur. See README.md for what is and is not implemented.
package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func main() {
	nsgo.Run(Root,
		nsgo.WindowSize(1280, 820),
		// Windows 11 22H2+: Mica backdrop. macOS: system vibrancy material.
		// Linux (composited): translucent material. Ignored elsewhere.
		nsgo.WindowMaterial(core.WindowMaterialMica),
	)
}

var (
	ink      = core.RGB(0x1c1c1e)
	muted    = core.RGB(0x8a8a8e)
	line     = core.RGBA(0x000000, 0.08)
	accent   = core.RGB(0x0a84ff)
	cardBG   = core.RGBA(0xffffff, 0.72)
	thumbA   = core.RGB(0x9fc7e8)
	thumbB   = core.RGB(0xf2d8a7)
	thumbC   = core.RGB(0x4a6b4f)
	thumbD   = core.RGB(0x2e4a34)
	playhead = core.RGB(0xff3b30)
)

// glass is the Liquid Glass surface used for floating chrome. On macOS/iOS 26
// GlassEffect draws real Liquid Glass; BackdropFilters blur is the fallback
// on Windows/Linux/web/Android 12.
func glass(radius core.Points) core.Style {
	return core.Style{
		Background:       core.RGBA(0xffffff, 0.55),
		BackdropFilters:  []core.Filter{core.Blur(18)},
		GlassEffect:      core.GlassRegular,
		GlassInteractive: true,
		CornerRadius:     radius,
		BorderWidth:      1,
		BorderColor:      core.RGBA(0xffffff, 0.65),
	}
}

type editor struct {
	cx       *core.Scope
	page     *core.Signal[string] // trim | crop | straighten | options
	segments *core.Signal[[]Segment]
	selected *core.Signal[int]
	playhead *core.Signal[float64]
	playing  *core.Signal[bool]
	zoom     *core.Signal[float64]
	invert   *core.Signal[bool]
	ratio    *core.Signal[string]
	crop     *core.Signal[CropRect]
	mirror   *core.Signal[bool]
	status   *core.Signal[string]
	// Opened source file (empty path = demo placeholder state).
	sourcePath     *core.Signal[string]
	sourceName     *core.Signal[string]
	sourceWidth    *core.Signal[int]
	sourceHeight   *core.Signal[int]
	sourceDuration *core.Signal[float64]
	hasAudio       *core.Signal[bool]
	probed         *core.Signal[bool]
	// Probed source frame rate: rational string for ffmpeg + float for
	// display; empty/0 when unknown.
	sourceFrameRate *core.Signal[string]
	sourceFPS       *core.Signal[float64]
	// Output frame rate choice: "follow" (source rate, default) or a
	// fixed rate "24"/"25"/"30"/"50"/"60".
	outputFPSMode *core.Signal[string]
	// Export performance choices: mode auto/fast/precise, encoder
	// auto/software, preset veryfast/fast/medium.
	exportMode       *core.Signal[string]
	encoderChoice    *core.Signal[string]
	presetChoice     *core.Signal[string]
	sourceVideoCodec *core.Signal[string]
	sourceAudioCodec *core.Signal[string]
	videoRef         *core.Ref
	// Export execution state.
	exporting    *core.Signal[bool]
	exportPct    *core.Signal[float64]
	exportCancel func()
}

func Root(cx *core.Scope) core.Node {
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto, System: ui.SystemAuto})
	e := &editor{
		cx:               cx,
		page:             core.NewSignal(cx, "trim"),
		segments:         core.NewSignalFunc(cx, defaultSegments(), nil),
		selected:         core.NewSignal(cx, 2),
		playhead:         core.NewSignal(cx, 84.36),
		playing:          core.NewSignal(cx, false),
		zoom:             core.NewSignal(cx, 0.55),
		invert:           core.NewSignal(cx, false),
		ratio:            core.NewSignal(cx, "9:16"),
		crop:             core.NewSignal(cx, CropRect{X: 1380, Y: 120, W: 1080, H: 1920}),
		mirror:           core.NewSignal(cx, false),
		status:           core.NewSignal(cx, ""),
		sourcePath:       core.NewSignal(cx, ""),
		sourceName:       core.NewSignal(cx, DefaultSourceName),
		sourceWidth:      core.NewSignal(cx, DefaultSourceWidth),
		sourceHeight:     core.NewSignal(cx, DefaultSourceHeight),
		sourceDuration:   core.NewSignal(cx, DefaultSourceDuration),
		hasAudio:         core.NewSignal(cx, false),
		probed:           core.NewSignal(cx, false),
		sourceFrameRate:  core.NewSignal(cx, ""),
		sourceFPS:        core.NewSignal(cx, 0.0),
		outputFPSMode:    core.NewSignal(cx, "follow"),
		exportMode:       core.NewSignal(cx, "auto"),
		encoderChoice:    core.NewSignal(cx, "auto"),
		presetChoice:     core.NewSignal(cx, "veryfast"),
		sourceVideoCodec: core.NewSignal(cx, ""),
		sourceAudioCodec: core.NewSignal(cx, ""),
		videoRef:         &core.Ref{},
		exporting:        core.NewSignal(cx, false),
		exportPct:        core.NewSignal(cx, 0.0),
	}
	return core.View{
		Style: core.Style{FlexGrow: 1, Background: core.RGBA(0xf5f5f7, 0.82), Color: ink},
		Children: []core.Node{
			e.topBar(),
			core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, Gap: 0}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, Padding: core.Edges{Left: 14, Right: 14, Top: 10}, Gap: 8}, Children: []core.Node{
					e.preview(),
					e.transport(),
					core.Dynamic(func(*core.Scope) core.Node {
						if e.page.Get() == "crop" {
							return core.View{}
						}
						return e.timeline()
					}),
				}},
				e.sidePanel(),
			}},
			e.bottomBar(),
		},
	}
}

func (e *editor) sel() Segment {
	for _, s := range e.segments.Get() {
		if s.ID == e.selected.Get() {
			return s
		}
	}
	return e.segments.Get()[0]
}

func (e *editor) updateSel(fn func(*Segment)) {
	id := e.selected.Get()
	segs := append([]Segment(nil), e.segments.Get()...)
	for i := range segs {
		if segs[i].ID == id {
			fn(&segs[i])
		}
	}
	e.segments.Set(segs)
}

func txt(s string, size core.Points, color core.Color) core.Node {
	return core.Text{Content: s, Style: core.Style{FontSize: size, Color: color}}
}
func txtFunc(f func() string, size core.Points, color core.Color) core.Node {
	return core.Text{ContentFunc: f, Style: core.Style{FontSize: size, Color: color}}
}
func bold(s string, size core.Points) core.Node {
	return core.Text{Content: s, Style: core.Style{FontSize: size, FontWeight: ui.Semibold, Color: ink}}
}
func row(gap core.Points, children ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: gap}, Children: children}
}
func spacer() core.Node { return core.View{Style: core.Style{FlexGrow: 1}} }

func (e *editor) topBar() core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
			Padding: core.Edges{Left: 14, Right: 14, Top: 8, Bottom: 8}},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(22), Height: core.Pt(22), CornerRadius: 6, Background: accent,
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				Children: []core.Node{core.Text{Content: "S", Style: core.Style{Color: core.RGB(0xffffff), FontSize: 13, FontWeight: ui.Bold}}}},
			bold("快速剪辑", 14),
			txtFunc(func() string {
				if e.hasSource() {
					return e.sourceName.Get()
				}
				return DefaultSourceName
			}, 12, muted),
			ui.Button{Text: "打开视频", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "open", OnPress: e.openFile},
			spacer(),
			// Liquid Glass segmented control (blur fallback off Apple platforms).
			core.View{Style: glass(999), Children: []core.Node{
				ui.Tabs[string]{
					Options: []ui.Option[string]{
						{Value: "trim", Label: "剪辑", Icon: lucide.Scissors},
						{Value: "crop", Label: "画面裁剪", Icon: lucide.Crop},
						{Value: "straighten", Label: "自动转正", Icon: lucide.RotateCw},
						{Value: "options", Label: "选项", Icon: lucide.SlidersHorizontal},
					},
					Value: e.page.Get, OnChange: e.page.Set, Label: "编辑模式", TestID: "page-tabs",
				},
			}},
			spacer(),
			ui.IconButton{Icon: lucide.Undo2, Label: "撤销", Variant: ui.IconButtonGhost, OnPress: func() { e.status.Set("撤销（未接历史栈）") }},
			ui.IconButton{Icon: lucide.Redo2, Label: "重做", Variant: ui.IconButtonGhost, OnPress: func() { e.status.Set("重做（未接历史栈）") }},
		},
	}
}

// preview is the black stage. A real file would mount core.Video here; with no
// source opened it draws a gradient stand-in frame so layout/interaction can
// be exercised. The crop overlay appears on the crop page.
func (e *editor) preview() core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, Background: core.RGB(0x0b0b0d), CornerRadius: 14,
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Overflow: core.Hidden},
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				s := e.sel()
				return core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(10), Left: core.Pt(12),
					Background: core.RGBA(0x000000, 0.55), CornerRadius: 6, Padding: core.Edges{Left: 8, Right: 8, Top: 3, Bottom: 3}},
					Children: []core.Node{core.Text{
						Content: fmt.Sprintf("片段 %d · %s – %s", s.ID, fmtClock(s.Start), fmtClock(s.End)),
						Style:   core.Style{Color: core.RGB(0xffffff), FontSize: 11}}}}
			}),
			core.Dynamic(func(*core.Scope) core.Node { return e.previewFrame() }),
			core.View{Style: core.Style{Position: core.Absolute, Bottom: core.Pt(10), Right: core.Pt(14)},
				Children: []core.Node{core.Text{
					Content: "预览始终显示原媒体；速度与方向可预览，裁剪与淡入淡出在输出时生效",
					Style:   core.Style{Color: core.RGBA(0xffffff, 0.75), FontSize: 11}}}},
		},
	}
}

func (e *editor) cropOverlay() core.Node {
	return core.Dynamic(func(*core.Scope) core.Node {
		if e.page.Get() != "crop" {
			return core.View{}
		}
		c := e.crop.Get()
		// Map source pixels to % of the stand-in frame.
		left := float64(c.X) / float64(e.srcW()) * 100
		top := float64(c.Y) / float64(e.srcH()) * 100
		w := float64(c.W) / float64(e.srcW()) * 100
		h := float64(c.H) / float64(e.srcH()) * 100
		handles := []core.Node{}
		for _, p := range [][2]float64{{0, 0}, {50, 0}, {100, 0}, {0, 50}, {100, 50}, {0, 100}, {50, 100}, {100, 100}} {
			handles = append(handles, core.View{Style: core.Style{Position: core.Absolute,
				Left: core.Pct(float32(p[0])), Top: core.Pct(float32(p[1])), Width: core.Pt(9), Height: core.Pt(9),
				Margin: core.Edges{Left: -4.5, Top: -4.5}, Background: core.RGB(0xffffff), CornerRadius: 2}})
		}
		// Dragging the box moves the crop rect (clamped to the source).
		start := c
		box := core.View{
			Style: core.Style{Position: core.Absolute, Left: core.Pct(float32(left)), Top: core.Pct(float32(top)),
				Width: core.Pct(float32(w)), Height: core.Pct(float32(h)), BorderWidth: 2, BorderColor: core.RGB(0xffffff),
				Background: core.RGBA(0xffffff, 0.06)},
			OnPan: func(ev core.PanEvent) {
				if ev.Phase == core.GestureBegan {
					start = e.crop.Get()
				}
				// Frame is ~72% of ~900pt stage ≈ 650pt wide for 3840px.
				dx := int(float64(ev.Translation.X) * float64(e.srcW()) / 650)
				dy := int(float64(ev.Translation.Y) * float64(e.srcH()) / 365)
				nc := start
				nc.X = clampInt(start.X+dx, 0, e.srcW()-nc.W)
				nc.Y = clampInt(start.Y+dy, 0, e.srcH()-nc.H)
				e.crop.Set(nc)
			},
			Children: append([]core.Node{
				core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(6), Left: core.Pt(6),
					Background: accent, CornerRadius: 4, Padding: core.Edges{Left: 6, Right: 6, Top: 2, Bottom: 2}},
					Children: []core.Node{core.Text{
						Content: fmt.Sprintf("%d × %d · %s", c.W, c.H, e.ratio.Get()),
						Style:   core.Style{Color: core.RGB(0xffffff), FontSize: 11, FontWeight: ui.Semibold}}}},
				// Rule-of-thirds lines.
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pct(33.3), Top: core.Pt(0), Width: core.Pt(1), Height: core.Pct(100), Background: core.RGBA(0xffffff, 0.5)}},
				core.View{Style: core.Style{Position: core.Absolute, Left: core.Pct(66.6), Top: core.Pt(0), Width: core.Pt(1), Height: core.Pct(100), Background: core.RGBA(0xffffff, 0.5)}},
				core.View{Style: core.Style{Position: core.Absolute, Top: core.Pct(33.3), Left: core.Pt(0), Height: core.Pt(1), Width: core.Pct(100), Background: core.RGBA(0xffffff, 0.5)}},
				core.View{Style: core.Style{Position: core.Absolute, Top: core.Pct(66.6), Left: core.Pt(0), Height: core.Pt(1), Width: core.Pct(100), Background: core.RGBA(0xffffff, 0.5)}},
			}, handles...),
		}
		return box
	})
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (e *editor) transport() core.Node {
	step := func(d float64) func() {
		return func() { e.seekTo(e.playhead.Get() + d) }
	}
	return row(6,
		txtFunc(func() string { return fmtClock(e.playhead.Get()) }, 14, ink),
		txtFunc(func() string { return "/ " + fmtClock(e.srcDur()) }, 12, muted),
		spacer(),
		ui.IconButton{Icon: lucide.SkipBack, Label: "跳到片段起点", Variant: ui.IconButtonGhost,
			OnPress: func() { e.seekTo(e.sel().Start) }},
		ui.IconButton{Icon: lucide.ChevronLeft, Label: "上一帧", Variant: ui.IconButtonGhost, OnPress: step(-1.0 / 30)},
		core.Dynamic(func(*core.Scope) core.Node {
			icon := lucide.Play
			if e.playing.Get() {
				icon = lucide.Pause
			}
			return ui.IconButton{Icon: icon, Label: "播放/暂停", Variant: ui.IconButtonPrimary, Size: 40, TestID: "play",
				OnPress: func() {
					if e.playing.Get() {
						e.playing.Set(false)
						return
					}
					// Restart from the segment start when the playhead is
					// outside the selected segment.
					if ph := e.playhead.Get(); ph < e.sel().Start || ph >= e.sel().End {
						e.seekTo(e.sel().Start)
					} else if e.hasSource() {
						e.seekTo(ph)
					}
					e.playing.Set(true)
					if !e.hasSource() {
						e.tick()
					}
				}}
		}),
		ui.IconButton{Icon: lucide.ChevronRight, Label: "下一帧", Variant: ui.IconButtonGhost, OnPress: step(1.0 / 30)},
		ui.IconButton{Icon: lucide.SkipForward, Label: "跳到片段终点", Variant: ui.IconButtonGhost,
			OnPress: func() { e.seekTo(e.sel().End) }},
		spacer(),
		core.View{Style: func() core.Style {
			g := glass(999)
			g.Padding = core.Edges{Left: 10, Right: 10, Top: 4, Bottom: 4}
			return g
		}(),
			Children: []core.Node{txt("精度 1 帧", 12, ink)}},
		ui.IconButton{Icon: lucide.Volume2, Label: "音量", Variant: ui.IconButtonGhost, OnPress: func() {}},
	)
}

// tick advances the playhead while playing the placeholder (no file open);
// with a real file, core.Video OnProgress drives the playhead instead.
func (e *editor) tick() {
	e.cx.AfterFunc(100*time.Millisecond, func() {
		if !e.playing.Get() {
			return
		}
		v := e.playhead.Get() + 0.1*e.sel().Speed
		if v >= e.sel().End {
			v = e.sel().End
			e.playing.Set(false)
		}
		e.playhead.Set(v)
		if e.playing.Get() {
			e.tick()
		}
	})
}

func (e *editor) timeline() core.Node {
	return core.View{
		Style: core.Style{Background: cardBG, CornerRadius: 14, BorderWidth: 1, BorderColor: line,
			Padding: core.All(12), Gap: 8, GlassEffect: core.GlassRegular,
			BackdropFilters: []core.Filter{core.Blur(14)}},
		Children: []core.Node{
			row(8,
				ui.Button{Text: "新增片段", Icon: lucide.Plus, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: e.addSegment},
				ui.Button{Text: "在此分割", Icon: lucide.Scissors, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: e.splitAtPlayhead},
				ui.Button{Text: "设为起点", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					OnPress: func() { e.updateSel(func(s *Segment) { s.Start = e.playhead.Get() }) }},
				ui.Button{Text: "设为终点", Variant: ui.ButtonGhost, Size: ui.SizeSmall,
					OnPress: func() { e.updateSel(func(s *Segment) { s.End = e.playhead.Get() }) }},
				spacer(),
				ui.IconButton{Icon: lucide.ZoomOut, Label: "缩小时间轴", Variant: ui.IconButtonGhost,
					OnPress: func() { e.zoom.Set(maxF(0.1, e.zoom.Get()-0.1)) }},
				core.View{Style: core.Style{Width: core.Pt(130)}, Children: []core.Node{
					ui.Slider{Value: e.zoom.Get, OnChange: e.zoom.Set, Min: 0.1, Max: 1, Step: 0.05, Label: "时间轴缩放"},
				}},
				ui.IconButton{Icon: lucide.ZoomIn, Label: "放大时间轴", Variant: ui.IconButtonGhost,
					OnPress: func() { e.zoom.Set(minF(1, e.zoom.Get()+0.1)) }},
			),
			// Ruler
			row(0, rulerLabels()...),
			// Track: segment blocks + playhead. Clicking seeks.
			core.Dynamic(func(*core.Scope) core.Node { return e.track() }),
			row(8,
				txtFunc(func() string {
					return fmt.Sprintf("%d 个片段 · 总输出时长 %s", len(e.segments.Get()), fmtClock(totalOutput(e.segments.Get())))
				}, 11, muted),
				spacer(),
				txt("空格 播放 · ←/→ 逐帧 · Alt ↑/↓ 调整顺序 · Ctrl Z 撤销 · Delete 删除片段", 11, muted),
			),
		},
	}
}

func rulerLabels() []core.Node {
	var out []core.Node
	for _, s := range []string{"0:00", "0:30", "1:00", "1:30", "2:00", "2:30", "3:00", "3:30"} {
		out = append(out, core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{txt(s, 10, muted)}})
	}
	return out
}

func (e *editor) track() core.Node {
	children := []core.Node{
		core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0),
			Gradients:    []core.Gradient{core.LinearGradient(90, core.RGB(0xc9d6c5), core.RGB(0xe8d9c0), core.RGB(0xb9c9dd))},
			CornerRadius: 8}},
	}
	for _, s := range e.segments.Get() {
		seg := s
		left := seg.Start / e.srcDur() * 100
		w := seg.Duration() / e.srcDur() * 100
		border := core.RGBA(0xffffff, 0.0)
		bw := core.Points(1)
		if seg.ID == e.selected.Get() {
			border, bw = accent, 3
		}
		children = append(children, core.View{
			Style: core.Style{Position: core.Absolute, Left: core.Pct(float32(left)), Width: core.Pct(float32(w)),
				Top: core.Pt(2), Bottom: core.Pt(2), CornerRadius: 7, BorderWidth: bw, BorderColor: border,
				Background: core.RGBA(0x7fa8c9, 0.45), Padding: core.All(5)},
			OnPress: func(core.PressEvent) {
				e.selected.Set(seg.ID)
				e.seekTo(seg.Start)
			},
			Children: []core.Node{txt(fmt.Sprintf("片段 %d", seg.ID), 10, ink)},
		})
	}
	children = append(children, core.View{Style: core.Style{Position: core.Absolute,
		Left: core.Pct(float32(e.playhead.Get() / e.srcDur() * 100)), Top: core.Pt(-4), Bottom: core.Pt(-4),
		Width: core.Pt(2), Background: playhead}})
	return core.View{
		Style:    core.Style{Height: core.Pt(52), Position: core.Relative},
		Children: children,
		OnPan: func(ev core.PanEvent) {
			// Track width is unknown here; Position.X / 860 approximates the
			// stage width at the default window size. TODO: use OnLayout.
			v := float64(ev.Position.X) / 860 * e.srcDur()
			if v >= 0 && v <= e.srcDur() {
				e.seekTo(v)
			}
		},
	}
}

func (e *editor) addSegment() {
	segs := e.segments.Get()
	id := 1
	for _, s := range segs {
		if s.ID >= id {
			id = s.ID + 1
		}
	}
	start := e.playhead.Get()
	end := minF(e.srcDur(), start+10)
	e.segments.Set(append(append([]Segment(nil), segs...),
		Segment{ID: id, Start: start, End: end, Speed: 1}))
	e.selected.Set(id)
}

func (e *editor) splitAtPlayhead() {
	at := e.playhead.Get()
	segs := append([]Segment(nil), e.segments.Get()...)
	for i, s := range segs {
		if at > s.Start+0.1 && at < s.End-0.1 {
			id := 1
			for _, x := range segs {
				if x.ID >= id {
					id = x.ID + 1
				}
			}
			right := s
			right.ID, right.Start = id, at
			segs[i].End = at
			segs = append(segs, right)
			e.segments.Set(segs)
			e.selected.Set(id)
			return
		}
	}
	e.status.Set("播放头不在片段内，无法分割")
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// ---- side panel ----

func (e *editor) sidePanel() core.Node {
	return core.View{
		Style: core.Style{Width: core.Pt(300), Padding: core.All(14), Gap: 12,
			BorderWidth: 0, Borders: core.Edges{Left: 1}, BorderColor: line,
			Background: core.RGBA(0xffffff, 0.45), GlassEffect: core.GlassRegular,
			BackdropFilters: []core.Filter{core.Blur(16)}},
		Children: []core.Node{
			core.Dynamic(func(*core.Scope) core.Node {
				switch e.page.Get() {
				case "crop":
					return e.cropPanel()
				case "straighten":
					return e.simplePanel("自动转正", "检测画面水平线并自动旋转。当前片段旋转方向可在剪辑页手动调整；自动检测尚未接入。")
				case "options":
					return e.optionsPanel()
				default:
					return e.trimPanel()
				}
			}),
		},
	}
}

// exportOptions resolves the current UI state into export settings.
// "follow" locks the output to the probed source frame rate (empty when
// unknown, which keeps the old unlocked behaviour); a fixed choice locks
// to that rate regardless of the source.
func (e *editor) exportOptions() ExportOptions {
	opts := ExportOptions{
		Mirror: e.mirror.Get(), HasAudio: e.hasAudio.Get(),
		SourceWidth: e.srcW(), SourceHeight: e.srcH(),
		VideoCodec: e.sourceVideoCodec.Get(), AudioCodec: e.sourceAudioCodec.Get(),
		Mode: e.exportMode.Get(), Preset: e.presetChoice.Get(),
		Encoder: ResolveEncoder(e.encoderChoice.Get()),
	}
	if mode := e.outputFPSMode.Get(); mode == "follow" {
		opts.FPS = e.sourceFrameRate.Get()
		opts.FollowSourceFPS = true
	} else {
		opts.FPS = mode
	}
	return opts
}

// sourceFPSText describes the probed source frame rate for the UI.
func (e *editor) sourceFPSText() string {
	if !e.hasSource() {
		return "未打开视频"
	}
	if e.sourceFPS.Get() <= 0 {
		return "未知（ffprobe 未探到）"
	}
	s := formatFPS(e.sourceFPS.Get()) + " fps"
	if r := e.sourceFrameRate.Get(); r != "" && !strings.HasSuffix(r, "/1") {
		s += "（" + r + "）"
	}
	return s
}

func (e *editor) optionsPanel() core.Node {
	return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
		bold("选项", 14),
		e.settingRow("源帧率", txtFunc(e.sourceFPSText, 12, muted)),
		e.settingRow("输出帧率", ui.Select[string]{
			Options: []ui.Option[string]{
				{Value: "follow", Label: "追随源帧率"},
				{Value: "24", Label: "24 fps"},
				{Value: "25", Label: "25 fps"},
				{Value: "30", Label: "30 fps"},
				{Value: "50", Label: "50 fps"},
				{Value: "60", Label: "60 fps"},
			},
			Value: e.outputFPSMode.Get, OnChange: e.outputFPSMode.Set,
			Label: "输出帧率", Style: core.Style{Width: core.Pt(140)},
		}),
		txt("默认追随源帧率：片段变速只改变时长，不改变输出帧率。源帧率未知时不锁定。选固定值则所有片段统一转换为该帧率。", 11, muted),
		e.settingRow("导出模式", ui.Select[string]{
			Options: []ui.Option[string]{
				{Value: "auto", Label: "自动（无损优先）"},
				{Value: "fast", Label: "快速无损"},
				{Value: "precise", Label: "精确重编码"},
			},
			Value: e.exportMode.Get, OnChange: e.exportMode.Set,
			Label: "导出模式", Style: core.Style{Width: core.Pt(140)},
		}),
		txt("纯剪切（无裁剪/旋转/变速/淡入淡出）自动走无损直拷，不重新编码、快很多，但起点对齐到关键帧（可能提前数秒）；精确重编码逐帧准确。", 11, muted),
		e.settingRow("编码器", ui.Select[string]{
			Options: []ui.Option[string]{
				{Value: "auto", Label: "自动（硬件优先）"},
				{Value: "software", Label: "软件 x264"},
			},
			Value: e.encoderChoice.Get, OnChange: e.encoderChoice.Set,
			Label: "编码器", Style: core.Style{Width: core.Pt(140)},
		}),
		e.settingRow("速度/质量", ui.Select[string]{
			Options: []ui.Option[string]{
				{Value: "veryfast", Label: "速度优先"},
				{Value: "fast", Label: "均衡"},
				{Value: "medium", Label: "质量优先"},
			},
			Value: e.presetChoice.Get, OnChange: e.presetChoice.Set,
			Label: "速度/质量", Style: core.Style{Width: core.Pt(140)},
		}),
		txtFunc(func() string {
			if EmbeddedFFmpegAvailable() {
				return "FFmpeg " + EmbeddedFFmpegVersion + " 已内嵌（自包含，无需另装），首次导出时解压到缓存目录。"
			}
			return "此构建未内嵌 FFmpeg，导出使用 PATH 中的 ffmpeg/ffprobe。"
		}, 11, muted),
		txt("导出参数见底栏「输出配置」。", 11, muted),
	}}
}

func (e *editor) simplePanel(title, body string) core.Node {
	return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
		bold(title, 14), txt(body, 12, muted),
	}}
}

func (e *editor) trimPanel() core.Node {
	children := []core.Node{
		row(6, bold("片段", 13), spacer(),
			ui.IconButton{Icon: lucide.Copy, Label: "复制片段", Variant: ui.IconButtonGhost, OnPress: func() {}},
			txt("Ctrl D", 11, muted),
			ui.IconButton{Icon: lucide.Trash, Label: "删除片段", Variant: ui.IconButtonGhost, OnPress: e.deleteSel},
			ui.IconButton{Icon: lucide.EllipsisVertical, Label: "更多", Variant: ui.IconButtonGhost, OnPress: func() {}},
		),
	}
	for _, s := range e.segments.Get() {
		seg := s
		bg := core.RGBA(0xffffff, 0.0)
		bar := core.RGBA(0x000000, 0.12)
		if seg.ID == e.selected.Get() {
			bg, bar = core.RGBA(0xffffff, 0.85), accent
		}
		speed := ""
		if seg.Speed != 1 {
			speed = fmt.Sprintf(" · %.2g×", seg.Speed)
		}
		children = append(children, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Background: bg,
				CornerRadius: 10, Padding: core.All(8)},
			OnPress: func(core.PressEvent) { e.selected.Set(seg.ID); e.seekTo(seg.Start) },
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(3), Height: core.Pt(34), CornerRadius: 2, Background: bar}},
				thumb(44, 26),
				core.View{Style: core.Style{FlexGrow: 1, Gap: 2}, Children: []core.Node{
					bold(fmt.Sprintf("片段 %d", seg.ID), 13),
					txt(fmt.Sprintf("%s – %s", fmtShort(seg.Start), fmtShort(seg.End)), 11, muted),
				}},
				txt(fmt.Sprintf("%.1f s%s", seg.OutputDuration(), speed), 12, muted),
			},
		})
	}
	s := e.sel()
	children = append(children,
		row(6, bold(fmt.Sprintf("片段 %d · 起点 / 终点", s.ID), 13), spacer(), txt("缩略图·新增", 10, core.RGB(0xbf5af2))),
		row(10, e.edgeCard("起点", s.Start, true), e.edgeCard("终点", s.End, false)),
		e.settingRow("速度", ui.Select[float64]{
			Options:  []ui.Option[float64]{{Value: 0.5, Label: "0.5×"}, {Value: 0.75, Label: "0.75×"}, {Value: 1, Label: "1×"}, {Value: 1.25, Label: "1.25×"}, {Value: 1.5, Label: "1.5×"}, {Value: 2, Label: "2×"}},
			Value:    func() float64 { return e.sel().Speed },
			OnChange: func(v float64) { e.updateSel(func(x *Segment) { x.Speed = v }) },
			Label:    "速度", Style: core.Style{Width: core.Pt(110)},
		}),
		e.settingRow("淡入 / 淡出", txt(fmt.Sprintf("%.1f s · %.1f s", s.FadeIn, s.FadeOut), 12, muted)),
		e.settingRow("裁剪", txtFunc(func() string {
			c := e.crop.Get()
			return fmt.Sprintf("%d×%d ›", c.W, c.H)
		}, 12, muted)),
		e.settingRow("旋转方向", ui.Select[int]{
			Options:  []ui.Option[int]{{Value: 0, Label: "保持原方向"}, {Value: 90, Label: "顺时针 90°"}, {Value: 180, Label: "180°"}, {Value: 270, Label: "逆时针 90°"}},
			Value:    func() int { return e.sel().Rotation },
			OnChange: func(v int) { e.updateSel(func(x *Segment) { x.Rotation = v }) },
			Label:    "旋转方向", Style: core.Style{Width: core.Pt(130)},
		}),
		row(8,
			ui.Button{Text: "播放片段", Icon: lucide.Play, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				OnPress: e.playSegment},
			ui.Button{Text: "预览结果", Icon: lucide.Eye, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				OnPress: func() { e.status.Set("预览结果：按输出参数预览尚未接入") }},
		),
		ui.Checkbox{Checked: e.invert.Get, OnChange: e.invert.Set, Text: "反选：去除所选片段"},
	)
	return core.View{Style: core.Style{Gap: 10}, Children: children}
}

func thumb(w, h core.Points) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(w), Height: core.Pt(h), CornerRadius: 5,
		Gradients: []core.Gradient{core.LinearGradient(180, thumbA, thumbB, thumbC)}}}
}

func (e *editor) edgeCard(label string, at float64, isStart bool) core.Node {
	nudge := func(d float64) func() {
		return func() {
			e.updateSel(func(s *Segment) {
				if isStart {
					s.Start = maxF(0, minF(s.End-0.1, s.Start+d))
					e.seekTo(s.Start)
				} else {
					s.End = minF(e.srcDur(), maxF(s.Start+0.1, s.End+d))
					e.seekTo(s.End)
				}
			})
		}
	}
	return core.View{Style: core.Style{FlexGrow: 1, Gap: 6}, Children: []core.Node{
		core.View{Style: core.Style{Height: core.Pt(64), CornerRadius: 8,
			Gradients: []core.Gradient{core.LinearGradient(180, core.RGB(0xc9a7eb), thumbB, thumbD)}},
			Children: []core.Node{
				core.View{Style: core.Style{Position: core.Absolute, Top: core.Pt(5), Left: core.Pt(5),
					Background: accent, CornerRadius: 4, Padding: core.Edges{Left: 5, Right: 5, Top: 1, Bottom: 1}},
					Children: []core.Node{core.Text{Content: label, Style: core.Style{Color: core.RGB(0xffffff), FontSize: 10}}}},
			}},
		row(2,
			ui.IconButton{Icon: lucide.ChevronLeft, Label: label + " -1帧", Variant: ui.IconButtonGhost, OnPress: nudge(-1.0 / 30)},
			txt(fmtClock(at), 12, ink),
			ui.IconButton{Icon: lucide.ChevronRight, Label: label + " +1帧", Variant: ui.IconButtonGhost, OnPress: nudge(1.0 / 30)},
		),
		ui.Button{Text: "跳转到" + label, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
			OnPress: func() { e.seekTo(at) }},
	}}
}

func (e *editor) settingRow(label string, control core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter,
		Background: core.RGBA(0xffffff, 0.75), CornerRadius: 10, Padding: core.Edges{Left: 12, Right: 12, Top: 8, Bottom: 8}},
		Children: []core.Node{txt(label, 13, ink), spacer(), control}}
}

func (e *editor) deleteSel() {
	segs := e.segments.Get()
	if len(segs) <= 1 {
		return
	}
	var out []Segment
	for _, s := range segs {
		if s.ID != e.selected.Get() {
			out = append(out, s)
		}
	}
	e.segments.Set(out)
	e.selected.Set(out[0].ID)
}

func (e *editor) cropPanel() core.Node {
	ratios := []string{"自由选区", "原画面比例", "16:9", "4:3", "1:1", "9:16"}
	chips := []core.Node{}
	for _, r := range ratios {
		ratio := r
		variant := ui.ButtonSecondary
		if e.ratio.Get() == ratio {
			variant = ui.ButtonPrimary
		}
		chips = append(chips, ui.Button{Text: ratio, Variant: variant, Size: ui.SizeSmall,
			OnPress: func() { e.applyRatio(ratio) }})
	}
	c := e.crop.Get()
	numField := func(label string, val int, set func(int)) core.Node {
		return e.settingRow(label, core.View{Style: core.Style{Width: core.Pt(90)}, Children: []core.Node{
			ui.Input{Value: func() string { return strconv.Itoa(val) },
				OnChange: func(s string) {
					if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
						set(n)
					}
				}, Label: label},
		}})
	}
	return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
		bold("选区比例", 13),
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: chips},
		bold("精确坐标", 13),
		numField("X", c.X, func(n int) { nc := e.crop.Get(); nc.X = clampInt(n, 0, e.srcW()-nc.W); e.crop.Set(nc) }),
		numField("Y", c.Y, func(n int) { nc := e.crop.Get(); nc.Y = clampInt(n, 0, e.srcH()-nc.H); e.crop.Set(nc) }),
		numField("宽度", c.W, func(n int) { nc := e.crop.Get(); nc.W = clampInt(n, 16, e.srcW()-nc.X); e.crop.Set(nc) }),
		numField("高度", c.H, func(n int) { nc := e.crop.Get(); nc.H = clampInt(n, 16, e.srcH()-nc.Y); e.crop.Set(nc) }),
		row(8,
			ui.Button{Text: "应用坐标", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				OnPress: func() { e.status.Set("坐标已应用到选区") }},
			ui.Button{Text: "重置选区", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
				OnPress: func() { e.crop.Set(CropRect{0, 0, e.srcW(), e.srcH()}); e.ratio.Set("原画面比例") }},
		),
		bold("方向", 13),
		e.settingRow("旋转方向", ui.Select[int]{
			Options:  []ui.Option[int]{{Value: 0, Label: "保持原方向"}, {Value: 90, Label: "顺时针 90°"}, {Value: 180, Label: "180°"}, {Value: 270, Label: "逆时针 90°"}},
			Value:    func() int { return e.sel().Rotation },
			OnChange: func(v int) { e.updateSel(func(x *Segment) { x.Rotation = v }) },
			Label:    "旋转方向", Style: core.Style{Width: core.Pt(130)},
		}),
		e.settingRow("水平镜像", ui.Switch{Checked: e.mirror.Get, OnChange: e.mirror.Set, Label: "水平镜像"}),
		ui.Button{Text: "将选区用于去除水印", Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
			OnPress: func() { e.status.Set("去水印：选区已记录，delogo 滤镜尚未接入导出") }},
		txt("拖动选区框移动，方向键微调，Shift 加速，Esc 撤销本次拖动。预览始终显示原画面，裁剪在输出时生效。", 11, muted),
	}}
}

func (e *editor) applyRatio(r string) {
	e.ratio.Set(r)
	sw, sh := e.srcW(), e.srcH()
	var c CropRect
	switch r {
	case "9:16":
		c.H = sh
		c.W = sh * 9 / 16
		if c.W > sw {
			c.W, c.H = sw, sw*16/9
		}
	case "16:9":
		c.W = sw
		c.H = sw * 9 / 16
		if c.H > sh {
			c.H, c.W = sh, sh*16/9
		}
	case "4:3":
		c.H = sh
		c.W = sh * 4 / 3
		if c.W > sw {
			c.W, c.H = sw, sw*3/4
		}
	case "1:1":
		c.W, c.H = min(sw, sh), min(sw, sh)
	case "原画面比例":
		c = CropRect{0, 0, sw, sh}
	default:
		return
	}
	c.X = (sw - c.W) / 2
	c.Y = (sh - c.H) / 2
	e.crop.Set(clampCrop(c, sw, sh))
}

func (e *editor) bottomBar() core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
			Padding: core.Edges{Left: 14, Right: 14, Top: 8, Bottom: 10},
			Borders: core.Edges{Top: 1}, BorderColor: line},
		Children: []core.Node{
			txtFunc(func() string {
				if e.status.Get() != "" {
					return e.status.Get()
				}
				s := e.sel()
				c := e.crop.Get()
				return fmt.Sprintf("片段 %d · 裁剪 %d×%d · 顺时针 %d° · %.2g×", s.ID, c.W, c.H, s.Rotation, s.Speed)
			}, 12, muted),
			spacer(),
			ui.Button{Text: "输出配置…", Variant: ui.ButtonSecondary, OnPress: func() {
				input, output := e.sourcePath.Get(), "output.mp4"
				if input == "" {
					input = "（未打开视频）"
				} else {
					output = e.defaultOutputPath()
				}
				plan := BuildExportPlan(input, output, e.segments.Get(),
					clampCrop(e.crop.Get(), e.srcW(), e.srcH()), e.exportOptions())
				e.status.Set("ffmpeg " + strings.Join(plan.Args, " "))
			}},
			core.Dynamic(func(*core.Scope) core.Node {
				if e.exporting.Get() {
					return row(8,
						txtFunc(func() string {
							return fmt.Sprintf("导出中 %.0f%%", e.exportPct.Get()*100)
						}, 12, ink),
						ui.Button{Text: "取消导出", Variant: ui.ButtonSecondary, TestID: "export-cancel", OnPress: e.cancelExport},
					)
				}
				return ui.Button{Text: "导出视频 →", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, TestID: "export", OnPress: e.startExport}
			}),
		},
	}
}
