package monitoring

import (
	"image"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
)

type chartInteraction struct {
	tags map[string]*int

	hoverActive bool
	hoverChart  string
	hoverMs     int64

	dragging      bool
	dragChart     string
	dragPointerID pointer.ID
	dragStartMs   int64
	dragCurrentMs int64

	customWindow  bool
	customStartMs int64
	customEndMs   int64
}

type chartGeometry struct {
	left   float32
	top    float32
	right  float32
	bottom float32
}

func (m *monitorApp) chartTag(title string) *int {
	if m.chart.tags == nil {
		m.chart.tags = make(map[string]*int)
	}
	tag := m.chart.tags[title]
	if tag == nil {
		tag = new(int)
		m.chart.tags[title] = tag
	}
	return tag
}

func chartTimeAtX(x float32, geom chartGeometry, window chartWindow) int64 {
	width := geom.right - geom.left
	if width <= 0 || window.endMs <= window.startMs {
		return window.endMs
	}
	fraction := float64((x - geom.left) / width)
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	return window.startMs + int64(fraction*float64(window.endMs-window.startMs)+0.5)
}

func chartXAtTime(timestamp int64, geom chartGeometry, window chartWindow) float32 {
	width := geom.right - geom.left
	if width <= 0 || window.endMs <= window.startMs {
		return geom.left
	}
	fraction := float64(timestamp-window.startMs) / float64(window.endMs-window.startMs)
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1 {
		fraction = 1
	}
	return geom.left + float32(fraction)*width
}

func (m *monitorApp) processChartPointer(gtx layout.Context, spec chartSpec, geom chartGeometry, window chartWindow) {
	tag := m.chartTag(spec.Title)
	changed := false
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: tag,
			Kinds:  pointer.Enter | pointer.Move | pointer.Leave | pointer.Press | pointer.Release | pointer.Drag | pointer.Cancel,
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Enter, pointer.Move:
			if m.chart.dragging && m.chart.dragChart == spec.Title {
				timestamp := chartTimeAtX(pe.Position.X, geom, window)
				if m.chart.dragCurrentMs != timestamp || !m.chart.hoverActive {
					m.chart.dragCurrentMs = timestamp
					m.chart.hoverActive = true
					m.chart.hoverChart = spec.Title
					m.chart.hoverMs = timestamp
					changed = true
				}
			} else {
				timestamp := chartTimeAtX(pe.Position.X, geom, window)
				if !m.chart.hoverActive || m.chart.hoverChart != spec.Title || m.chart.hoverMs != timestamp {
					m.chart.hoverActive = true
					m.chart.hoverChart = spec.Title
					m.chart.hoverMs = timestamp
					changed = true
				}
			}
		case pointer.Press:
			if pe.Buttons.Contain(pointer.ButtonPrimary) {
				timestamp := chartTimeAtX(pe.Position.X, geom, window)
				m.chart.dragging = true
				m.chart.dragChart = spec.Title
				m.chart.dragPointerID = pe.PointerID
				m.chart.dragStartMs = timestamp
				m.chart.dragCurrentMs = timestamp
				m.chart.hoverActive = true
				m.chart.hoverChart = spec.Title
				m.chart.hoverMs = timestamp
				changed = true
			}
		case pointer.Drag:
			if m.chart.dragging && m.chart.dragChart == spec.Title && pe.PointerID == m.chart.dragPointerID {
				timestamp := chartTimeAtX(pe.Position.X, geom, window)
				if m.chart.dragCurrentMs != timestamp {
					m.chart.dragCurrentMs = timestamp
					m.chart.hoverActive = true
					m.chart.hoverChart = spec.Title
					m.chart.hoverMs = timestamp
					changed = true
				}
			}
		case pointer.Release:
			if m.chart.dragging && m.chart.dragChart == spec.Title && pe.PointerID == m.chart.dragPointerID {
				timestamp := chartTimeAtX(pe.Position.X, geom, window)
				startMs, endMs := m.chart.dragStartMs, timestamp
				if endMs < startMs {
					startMs, endMs = endMs, startMs
				}
				m.chart.dragging = false
				m.chart.dragChart = ""
				m.chart.dragPointerID = 0
				m.chart.hoverActive = true
				m.chart.hoverChart = spec.Title
				m.chart.hoverMs = timestamp
				if endMs-startMs >= 1000 {
					m.chart.customWindow = true
					m.chart.customStartMs = startMs
					m.chart.customEndMs = endMs
				}
				changed = true
			}
		case pointer.Cancel:
			if m.chart.dragging && m.chart.dragChart == spec.Title {
				m.chart.dragging = false
				m.chart.dragChart = ""
				m.chart.dragPointerID = 0
				changed = true
			}
		case pointer.Leave:
			if !m.chart.dragging && m.chart.hoverActive && m.chart.hoverChart == spec.Title {
				m.chart.hoverActive = false
				m.chart.hoverChart = ""
				changed = true
			}
		}
	}
	if changed {
		m.invalidate()
	}
}

func (m *monitorApp) drawChartInteraction(gtx layout.Context, spec chartSpec, geom chartGeometry, window chartWindow) {
	if m.chart.dragging {
		startMs, endMs := m.chart.dragStartMs, m.chart.dragCurrentMs
		if endMs < startMs {
			startMs, endMs = endMs, startMs
		}
		if startMs < window.startMs {
			startMs = window.startMs
		}
		if endMs > window.endMs {
			endMs = window.endMs
		}
		if endMs > startMs {
			x1 := chartXAtTime(startMs, geom, window)
			x2 := chartXAtTime(endMs, geom, window)
			selectionColor := colorAccent
			selectionColor.A = 45
			rect := image.Rect(int(x1), int(geom.top), int(x2), int(geom.bottom))
			paint.FillShape(gtx.Ops, selectionColor, clip.Rect(rect).Op())
		}
	}
	if !m.chart.hoverActive || m.chart.hoverMs < window.startMs || m.chart.hoverMs > window.endMs {
		return
	}
	x := chartXAtTime(m.chart.hoverMs, geom, window)
	lineColor := colorAccent
	lineColor.A = 180
	thickness := gtx.Dp(unit.Dp(1))
	if thickness < 1 {
		thickness = 1
	}
	paint.FillShape(gtx.Ops, lineColor, clip.Rect{
		Min: image.Pt(int(x), int(geom.top)),
		Max: image.Pt(int(x)+thickness, int(geom.bottom)),
	}.Op())
	if m.chart.hoverChart == spec.Title {
		labelWidth := gtx.Dp(unit.Dp(64))
		labelHeight := gtx.Dp(unit.Dp(16))
		cx := int(x)
		if cx-labelWidth/2 < int(geom.left) {
			cx = int(geom.left) + labelWidth/2
		}
		if cx+labelWidth/2 > int(geom.right) {
			cx = int(geom.right) - labelWidth/2
		}
		rect := image.Rect(cx-labelWidth/2, int(geom.top)-labelHeight-2, cx+labelWidth/2, int(geom.top)-2)
		m.drawTextInRect(gtx, time.UnixMilli(m.chart.hoverMs).Format("15:04:05"), rect, 10, colorMuted, text.Middle)
	}
}

func (m *monitorApp) registerChartPointer(gtx layout.Context, spec chartSpec, geom chartGeometry) {
	tag := m.chartTag(spec.Title)
	area := clip.Rect{
		Min: image.Pt(int(geom.left), int(geom.top)),
		Max: image.Pt(int(geom.right), int(geom.bottom)),
	}
	defer area.Push(gtx.Ops).Pop()
	pointer.CursorCrosshair.Add(gtx.Ops)
	event.Op(gtx.Ops, tag)
}
