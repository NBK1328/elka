package monitoring

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (m *monitorApp) layoutThresholds(gtx layout.Context) layout.Dimensions {
	if m.thresholdApply.Clicked(gtx) {
		m.applyThresholdEditors()
	}
	rows := [][4]string{
		{"CPU", "cpuWarn", "cpuCrit", "%"},
		{"IOWait", "ioWaitWarn", "ioWaitCrit", "%"},
		{"RAM", "ramWarn", "ramCrit", "%"},
		{"Swap", "swapWarn", "swapCrit", "%"},
		{"Disk", "diskWarn", "diskCrit", "%"},
		{"Disk await", "diskAwaitWarn", "diskAwaitCrit", "мс"},
		{"Load на ядро", "loadWarn", "loadCrit", "LA"},
	}
	return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Критические уровни", 16, colorFg)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, "Warn — предупреждение, crit — критический уровень. Для Load значения задаются на одно ядро CPU и умножаются на их число.", 13, colorMuted)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Метрика", 12, colorMuted) }),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Warn", 12, colorMuted) }),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Crit", 12, colorMuted) }),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min.X = gtx.Dp(unit.Dp(30))
										return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(30)), 1)}
									}),
								)
							})
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.thresholdsList.Layout(gtx, len(rows), func(gtx layout.Context, index int) layout.Dimensions {
						row := rows[index]
						return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Gap: gtx.Dp(unit.Dp(10))}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.label(gtx, row[0], 15, colorFg)
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.editor(gtx, m.thresholdEditors[row[1]], "warn")
								}),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.editor(gtx, m.thresholdEditors[row[2]], "crit")
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min.X = gtx.Dp(unit.Dp(30))
									return m.label(gtx, row[3], 13, colorMuted)
								}),
							)
						})
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							btn := material.Button(m.theme, &m.thresholdApply, "Применить и сохранить")
							btn.Background = colorAccent
							btn.Color = colorBg
							return btn.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, m.thresholdStatus, 14, colorMuted)
							})
						}),
					)
				})
			}),
		)
	})
}

func (m *monitorApp) applyThresholdEditors() {
	read := func(key string) (float64, bool) {
		editor, ok := m.thresholdEditors[key]
		if !ok {
			return 0, false
		}
		var value float64
		if _, err := fmt.Sscanf(strings.TrimSpace(editor.Text()), "%f", &value); err != nil {
			return 0, false
		}
		return value, true
	}
	next := Thresholds{}
	keys := []struct {
		field *float64
		key   string
	}{
		{&next.CPUWarn, "cpuWarn"}, {&next.CPUCrit, "cpuCrit"},
		{&next.IOWaitWarn, "ioWaitWarn"}, {&next.IOWaitCrit, "ioWaitCrit"},
		{&next.RAMWarn, "ramWarn"}, {&next.RAMCrit, "ramCrit"},
		{&next.SwapWarn, "swapWarn"}, {&next.SwapCrit, "swapCrit"},
		{&next.DiskWarn, "diskWarn"}, {&next.DiskCrit, "diskCrit"},
		{&next.DiskAwaitWarn, "diskAwaitWarn"}, {&next.DiskAwaitCrit, "diskAwaitCrit"},
		{&next.LoadPerCoreWarn, "loadWarn"}, {&next.LoadPerCoreCrit, "loadCrit"},
	}
	for _, item := range keys {
		value, ok := read(item.key)
		if !ok {
			m.thresholdStatus = "Введите число во все поля порогов"
			m.invalidate()
			return
		}
		*item.field = value
	}
	next = next.normalized()
	m.mu.Lock()
	m.thresholds = next
	m.mu.Unlock()
	m.syncThresholdEditors()
	if err := saveThresholds(m.cfg.AppDir, next); err != nil {
		m.thresholdStatus = "Не удалось сохранить: " + err.Error()
	} else {
		m.thresholdStatus = "Пороги сохранены"
	}
	m.invalidate()
}
