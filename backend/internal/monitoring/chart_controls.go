package monitoring

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

var chartRangeOptions = []float64{1, 5, 10, 15, 30, 60, 120, 240}

type chartDropdownState struct {
	button      widget.Clickable
	customClick widget.Clickable
	applyClick  widget.Clickable
	cancelClick widget.Clickable
	editor      widget.Editor
	open        bool
	custom      bool
	customError string
}

type chartMenuItem struct {
	label    string
	click    *widget.Clickable
	selected bool
	accent   bool
}

func formatRangeOption(minutes float64) string {
	if minutes >= 60 {
		hours := minutes / 60
		return fmt.Sprintf("%s ч", formatMinutes(hours))
	}
	return fmt.Sprintf("%s мин", formatMinutes(minutes))
}

func (m *monitorApp) closeChartMenus() {
	if m.rangeDropdown.open || m.intervalDropdown.open {
		m.rangeDropdown.open = false
		m.rangeDropdown.custom = false
		m.rangeDropdown.customError = ""
		m.intervalDropdown.open = false
		m.intervalDropdown.custom = false
		m.intervalDropdown.customError = ""
		m.invalidate()
	}
}

func (m *monitorApp) layoutRangeControl(gtx layout.Context) layout.Dimensions {
	state := &m.rangeDropdown
	if !state.open {
		state.custom = false
		state.customError = ""
	}
	if state.button.Clicked(gtx) {
		state.open = !state.open
		state.custom = false
		state.customError = ""
		if state.open {
			m.intervalDropdown.open = false
			m.intervalDropdown.custom = false
			m.intervalDropdown.customError = ""
		}
		m.invalidate()
	}

	label := fmt.Sprintf("За %s мин", formatMinutes(m.chartMinutes))
	if m.chart.customWindow {
		label = fmt.Sprintf("%s–%s",
			time.UnixMilli(m.chart.customStartMs).Format("15:04"),
			time.UnixMilli(m.chart.customEndMs).Format("15:04"))
	}

	entries := make([]chartMenuItem, 0, len(chartRangeOptions)+2)
	if state.open && state.custom {
		if state.cancelClick.Clicked(gtx) {
			state.custom = false
			state.customError = ""
			state.open = false
			m.invalidate()
		}
		apply := state.applyClick.Clicked(gtx)
		if apply {
			if minutes, ok := parseRangeMinutes(state.editor.Text()); ok {
				m.chartMinutes = minutes
				m.chart.customWindow = false
				state.open = false
				state.custom = false
				state.customError = ""
				m.invalidate()
			} else {
				state.customError = "от 1 до 1440 минут"
				m.invalidate()
			}
		}
	} else if state.open {
		clicked := -1
		if m.chart.customWindow && m.chartResetClick.Clicked(gtx) {
			m.chart.customWindow = false
			state.open = false
			m.invalidate()
		}
		for index := range chartRangeOptions {
			if m.rangePresetClicks[index].Clicked(gtx) {
				clicked = index
			}
		}
		if clicked >= 0 {
			m.chart.customWindow = false
			m.chartMinutes = chartRangeOptions[clicked]
			state.open = false
			m.invalidate()
		}
		if state.customClick.Clicked(gtx) {
			state.custom = true
			state.customError = ""
			state.editor.SetText(strconv.FormatFloat(m.chartMinutes, 'f', -1, 64))
			state.editor.SetCaret(0, len(state.editor.Text()))
			m.invalidate()
		}
	}

	if state.open && !state.custom {
		if m.chart.customWindow {
			entries = append(entries, chartMenuItem{
				label: "Сбросить выделение",
				click: &m.chartResetClick,
			})
		}
		for index, minutes := range chartRangeOptions {
			entries = append(entries, chartMenuItem{
				label:    formatRangeOption(minutes),
				click:    &m.rangePresetClicks[index],
				selected: !m.chart.customWindow && minutes == m.chartMinutes,
			})
		}
		entries = append(entries, chartMenuItem{
			label:  "Своё значение…",
			click:  &state.customClick,
			accent: true,
		})
	}

	rangeWidth := gtx.Dp(unit.Dp(30)) + len([]rune(label))*gtx.Dp(unit.Dp(7))
	if minimum := gtx.Dp(unit.Dp(72)); rangeWidth < minimum {
		rangeWidth = minimum
	}
	dims := m.layoutChartDropdownButton(gtx, &state.button, label, rangeWidth, state.open)
	if state.open && state.custom {
		m.drawRangeCustomPanel(gtx, dims.Size)
	} else if state.open && len(entries) > 0 {
		m.drawChartDropdownMenu(gtx, dims.Size, gtx.Dp(unit.Dp(168)), entries)
	}
	return dims
}

func (m *monitorApp) layoutIntervalControl(gtx layout.Context) layout.Dimensions {
	state := &m.intervalDropdown
	if !state.open {
		state.custom = false
		state.customError = ""
	}
	if state.button.Clicked(gtx) {
		state.open = !state.open
		state.custom = false
		state.customError = ""
		if state.open {
			m.rangeDropdown.open = false
			m.rangeDropdown.custom = false
			m.rangeDropdown.customError = ""
		}
		m.invalidate()
	}

	entries := make([]chartMenuItem, 0, len(sampleIntervalOptions)+1)
	if state.open && state.custom {
		if state.cancelClick.Clicked(gtx) {
			state.custom = false
			state.customError = ""
			state.open = false
			m.invalidate()
		}
		apply := state.applyClick.Clicked(gtx)
		if apply {
			if seconds, ok := parseIntervalSeconds(state.editor.Text()); ok {
				m.setSampleInterval(seconds)
				state.open = false
				state.custom = false
				state.customError = ""
				m.invalidate()
			} else {
				state.customError = "от 1 до 3600 секунд"
				m.invalidate()
			}
		}
	} else if state.open {
		clicked := -1
		for index := range sampleIntervalOptions {
			if m.sampleIntervalClicks[index].Clicked(gtx) {
				clicked = index
			}
		}
		if clicked >= 0 {
			m.setSampleInterval(sampleIntervalOptions[clicked])
			state.open = false
			m.invalidate()
		}
		if state.customClick.Clicked(gtx) {
			state.custom = true
			state.customError = ""
			state.editor.SetText(strconv.Itoa(m.sampleInterval))
			state.editor.SetCaret(0, len(state.editor.Text()))
			m.invalidate()
		}
	}

	if state.open && !state.custom {
		for index, seconds := range sampleIntervalOptions {
			entries = append(entries, chartMenuItem{
				label:    fmt.Sprintf("%d с", seconds),
				click:    &m.sampleIntervalClicks[index],
				selected: seconds == m.sampleInterval,
			})
		}
		entries = append(entries, chartMenuItem{
			label:  "Своё значение…",
			click:  &state.customClick,
			accent: true,
		})
	}

	label := fmt.Sprintf("Шаг %d с", m.sampleInterval)
	dims := m.layoutChartDropdownButton(gtx, &state.button, label, gtx.Dp(unit.Dp(82)), state.open)
	if state.open && state.custom {
		m.drawIntervalCustomPanel(gtx, dims.Size)
	} else if state.open && len(entries) > 0 {
		m.drawChartDropdownMenu(gtx, dims.Size, gtx.Dp(unit.Dp(132)), entries)
	}
	return dims
}

func parseRangeMinutes(value string) (float64, bool) {
	trimmed := strings.ReplaceAll(strings.TrimSpace(value), ",", ".")
	minutes, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(minutes) || math.IsInf(minutes, 0) || minutes < 1 || minutes > 1440 {
		return 0, false
	}
	return minutes, true
}

func parseIntervalSeconds(value string) (int, bool) {
	seconds, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || seconds < 1 || seconds > 3600 {
		return 0, false
	}
	return seconds, true
}

func (m *monitorApp) layoutChartDropdownButton(gtx layout.Context, click *widget.Clickable, label string, width int, open bool) layout.Dimensions {
	height := gtx.Dp(unit.Dp(25))
	dims := click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(width, height)
		gtx.Constraints.Max = image.Pt(width, height)
		background := colorInput
		textColor := colorFg
		if click.Hovered() {
			background = colorCard
			textColor = colorAccent
		}
		if open {
			background = colorCard
			textColor = colorAccent
		}
		rect := image.Rectangle{Max: image.Pt(width, height)}
		radius := gtx.Dp(unit.Dp(6))
		rr := clip.UniformRRect(rect, radius)
		paint.FillShape(gtx.Ops, background, rr.Op(gtx.Ops))
		border := float32(gtx.Dp(unit.Dp(1)))
		if border < 1 {
			border = 1
		}
		borderColor := colorGrid
		if open {
			borderColor = colorAccent
		}
		paint.FillShape(gtx.Ops, borderColor, clip.Stroke{Path: rr.Path(gtx.Ops), Width: border}.Op())
		return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					spacerWidth := gtx.Dp(unit.Dp(12))
					return layout.Dimensions{Size: image.Pt(spacerWidth, 0)}
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					labelWidget := material.Label(m.theme, 12, label)
					labelWidget.Color = textColor
					labelWidget.MaxLines = 1
					labelWidget.Alignment = text.Middle
					return labelWidget.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					chevron := "▾"
					if open {
						chevron = "▴"
					}
					spacerWidth := gtx.Dp(unit.Dp(12))
					gtx.Constraints.Min = image.Pt(spacerWidth, 0)
					gtx.Constraints.Max.X = spacerWidth
					chevronLabel := material.Label(m.theme, 10, chevron)
					chevronLabel.Color = textColor
					chevronLabel.Alignment = text.End
					chevronLabel.MaxLines = 1
					return chevronLabel.Layout(gtx)
				}),
			)
		})
	})
	return dims
}

func (m *monitorApp) dropdownPanelShadow(gtx layout.Context, width, height, radius int) {
	shadow := color.NRGBA{A: 90}
	paint.FillShape(gtx.Ops, shadow, clip.UniformRRect(image.Rect(0, 3, width, height+3), radius).Op(gtx.Ops))
	panel := image.Rect(0, 0, width, height)
	rr := clip.UniformRRect(panel, radius)
	paint.FillShape(gtx.Ops, colorCard, rr.Op(gtx.Ops))
	border := float32(gtx.Dp(unit.Dp(1)))
	if border < 1 {
		border = 1
	}
	paint.FillShape(gtx.Ops, colorGrid, clip.Stroke{Path: rr.Path(gtx.Ops), Width: border}.Op())
}

func (m *monitorApp) drawChartDropdownMenu(gtx layout.Context, buttonSize image.Point, width int, entries []chartMenuItem) {
	padding := gtx.Dp(unit.Dp(4))
	rowHeight := gtx.Dp(unit.Dp(26))
	menuHeight := padding*2 + rowHeight*len(entries)
	radius := gtx.Dp(unit.Dp(7))

	offsetX := buttonSize.X - width
	trans := op.Offset(image.Pt(offsetX, buttonSize.Y+4)).Push(gtx.Ops)
	defer trans.Pop()

	m.dropdownPanelShadow(gtx, width, menuHeight, radius)
	panel := image.Rect(0, 0, width, menuHeight)
	area := clip.Rect(panel).Push(gtx.Ops)
	defer area.Pop()
	for index, entry := range entries {
		rowGtx := gtx
		rowGtx.Constraints = layout.Exact(image.Pt(width-padding*2, rowHeight))
		rowOffset := op.Offset(image.Pt(padding, padding+index*rowHeight)).Push(gtx.Ops)
		entry.click.Layout(rowGtx, func(gtx layout.Context) layout.Dimensions {
			background := color.NRGBA{}
			if entry.selected {
				background = colorAccent
				background.A = 35
			} else if entry.click.Hovered() {
				background = colorInput
			}
			if background.A > 0 {
				paint.FillShape(gtx.Ops, background, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(unit.Dp(4))).Op(gtx.Ops))
			}
			textColor := colorFg
			if entry.selected || entry.accent {
				textColor = colorAccent
			}
			return layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = 0
						label := material.Label(m.theme, 12, entry.label)
						label.Color = textColor
						label.MaxLines = 1
						return label.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !entry.selected {
							return layout.Dimensions{}
						}
						gtx.Constraints.Min.Y = 0
						return m.label(gtx, "✓", 11, colorAccent)
					}),
				)
			})
		})
		rowOffset.Pop()
	}
}

func (m *monitorApp) drawRangeCustomPanel(gtx layout.Context, buttonSize image.Point) {
	m.drawChartCustomPanel(gtx, buttonSize, &m.rangeDropdown, gtx.Dp(unit.Dp(220)), "Свой диапазон, минут", "1–1440")
}

func (m *monitorApp) drawIntervalCustomPanel(gtx layout.Context, buttonSize image.Point) {
	m.drawChartCustomPanel(gtx, buttonSize, &m.intervalDropdown, gtx.Dp(unit.Dp(190)), "Свой шаг, секунд", "1–3600")
}

func (m *monitorApp) drawChartCustomPanel(gtx layout.Context, buttonSize image.Point, state *chartDropdownState, width int, title, hint string) {
	padding := gtx.Dp(unit.Dp(10))
	radius := gtx.Dp(unit.Dp(7))

	offsetX := buttonSize.X - width
	trans := op.Offset(image.Pt(offsetX, buttonSize.Y+4)).Push(gtx.Ops)
	defer trans.Pop()

	editorWidth := width - padding*2
	contentGtx := gtx
	contentGtx.Constraints = layout.Constraints{
		Min: image.Pt(editorWidth, 0),
		Max: image.Pt(editorWidth, 1000),
	}
	macro := op.Record(gtx.Ops)
	contentDims := layout.Flex{Axis: layout.Vertical}.Layout(contentGtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.label(gtx, title, 12, colorMuted)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = editorWidth
				gtx.Constraints.Max.X = editorWidth
				return m.editor(gtx, &state.editor, hint)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			message := hint
			messageColor := colorMuted
			if state.customError != "" {
				message = state.customError
				messageColor = colorCrit
			}
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, message, 11, messageColor)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(m.theme, &state.cancelClick, "Отмена")
						btn.Background = colorInput
						btn.Color = colorFg
						btn.TextSize = 12
						btn.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}
						return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, btn.Layout)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(m.theme, &state.applyClick, "Применить")
						btn.Background = colorAccent
						btn.Color = colorBg
						btn.TextSize = 12
						btn.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}
						return btn.Layout(gtx)
					}),
				)
			})
		}),
	)
	contentCall := macro.Stop()

	panelHeight := padding*2 + contentDims.Size.Y
	m.dropdownPanelShadow(gtx, width, panelHeight, radius)
	panel := image.Rect(0, 0, width, panelHeight)
	area := clip.Rect(panel).Push(gtx.Ops)
	defer area.Pop()
	contentOffset := op.Offset(image.Pt(padding, padding)).Push(gtx.Ops)
	contentCall.Add(gtx.Ops)
	contentOffset.Pop()
}
