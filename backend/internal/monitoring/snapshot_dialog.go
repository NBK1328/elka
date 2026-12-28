package monitoring

import (
	"fmt"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

type SnapshotOptions struct {
	UseSelectedRange     bool
	IncludeProcesses     bool
	IncludeCoreProcesses bool
	IncludeUsers         bool
}

func (m *monitorApp) layoutSnapshotDialog(gtx layout.Context) layout.Dimensions {
	m.mu.RLock()
	now := m.chartNowMs()
	allCount := len(m.history)
	minutes := m.chartMinutes
	selectedHistory, _ := m.chartSeriesWindow(m.history, now)
	selectedCount := len(selectedHistory)
	m.mu.RUnlock()

	if m.snapshotDialogRangeAllClick.Clicked(gtx) {
		m.snapshotUseSelectedRange = false
	}
	if m.snapshotDialogRangeSelectedClick.Clicked(gtx) {
		m.snapshotUseSelectedRange = true
	}
	if m.snapshotDialogCancelClick.Clicked(gtx) {
		m.snapshotDialogOpen = false
		m.invalidate()
	}
	if m.snapshotDialogSaveClick.Clicked(gtx) {
		options := SnapshotOptions{
			UseSelectedRange:     m.snapshotUseSelectedRange,
			IncludeProcesses:     m.snapshotIncludeProcesses.Value,
			IncludeCoreProcesses: m.snapshotIncludeCoreProcesses.Value,
			IncludeUsers:         m.snapshotIncludeUsers.Value,
		}
		m.snapshotDialogOpen = false
		m.takeSnapshot(options)
		return layout.Dimensions{Size: gtx.Constraints.Min}
	}

	return layout.UniformInset(unit.Dp(20)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Сохранение снапшота", 18, colorFg)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Выберите диапазон истории и дополнительные данные", 13, colorMuted)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Диапазон истории", 14, colorFg)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return m.optionButton(gtx, &m.snapshotDialogRangeAllClick,
									fmt.Sprintf("Весь буфер (%d точек)", allCount),
									!m.snapshotUseSelectedRange)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return m.optionButton(gtx, &m.snapshotDialogRangeSelectedClick,
									fmt.Sprintf("Выбранный диапазон (%s мин, %d точек)", formatMinutes(minutes), selectedCount),
									m.snapshotUseSelectedRange)
							}),
						)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Выбранный диапазон — окно графика с вкладки «Обзор» (Показывать за N минут).", 12, colorMuted)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Данные процессов", 14, colorFg)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.CheckBox(m.theme, &m.snapshotIncludeProcesses, "Общие процессы (все процессы сервера)").Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.CheckBox(m.theme, &m.snapshotIncludeCoreProcesses, "Процессы по каждому ядру CPU").Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Пользователи сервера", 14, colorFg)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.CheckBox(m.theme, &m.snapshotIncludeUsers, "Активные сеансы пользователей на сервере").Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "По умолчанию процессы и пользователи не включаются — снапшот сохраняется как раньше.", 12, colorMuted)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceEnd}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								btn := material.Button(m.theme, &m.snapshotDialogCancelClick, "Отмена")
								btn.Background = colorInput
								btn.Color = colorFg
								return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, btn.Layout)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								btn := material.Button(m.theme, &m.snapshotDialogSaveClick, "Сохранить")
								btn.Background = colorAccent
								btn.Color = colorBg
								return btn.Layout(gtx)
							}),
						)
					})
				}),
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	})
}
