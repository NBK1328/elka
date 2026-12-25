package monitoring

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (m *monitorApp) loadCoreProcesses(core int, name string) {
	m.mu.Lock()
	m.coreProcessesCore = core
	m.coreProcessesName = name
	m.coreProcesses = nil
	m.coreProcessesError = ""
	m.coreProcessesLoading = true
	m.mu.Unlock()
	m.invalidate()

	// Snapshot the desired CPU number locally so a second click cannot mix the results of two
	// different cores.
	go func(core int, name string) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("core processes panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.coreProcessesCore == core {
					m.coreProcessesLoading = false
					m.coreProcessesError = fmt.Sprintf("ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
		}()
		ctx, cancel := context.WithCancel(m.ctx)
		defer cancel()
		client, err := m.commandClient(m.ctx)
		var processes []CoreProcess
		if err == nil {
			processes, err = listCoreProcesses(ctx, client, core)
		}
		m.mu.Lock()
		if m.coreProcessesCore == core {
			m.coreProcessesLoading = false
			if err != nil {
				m.coreProcessesError = err.Error()
			} else {
				m.coreProcesses = processes
				m.coreProcessesError = ""
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}(core, name)
}

func (m *monitorApp) clearCoreProcesses() {
	m.mu.Lock()
	m.coreProcessesCore = -1
	m.coreProcessesName = ""
	m.coreProcesses = nil
	m.coreProcessesLoading = false
	m.coreProcessesError = ""
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) coreProcessesCard(gtx layout.Context) layout.Dimensions {
	if m.coreProcessesRefresh.Clicked(gtx) {
		m.mu.RLock()
		core := m.coreProcessesCore
		name := m.coreProcessesName
		m.mu.RUnlock()
		if core >= 0 {
			m.loadCoreProcesses(core, name)
		}
	}
	if m.coreProcessesClose.Clicked(gtx) {
		m.clearCoreProcesses()
	}

	m.mu.RLock()
	core := m.coreProcessesCore
	name := m.coreProcessesName
	loading := m.coreProcessesLoading
	errText := m.coreProcessesError
	processes := append([]CoreProcess(nil), m.coreProcesses...)
	m.mu.RUnlock()
	if core < 0 {
		return layout.Dimensions{}
	}

	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		title := fmt.Sprintf("Процессы на ядре %s", name)
		if name == "" {
			title = fmt.Sprintf("Процессы на ядре cpu%d", core)
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, title, 15, colorFg)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(m.theme, &m.coreProcessesRefresh, "Обновить")
						btn.Background = colorInput
						btn.Color = colorFg
						btn.TextSize = 13
						btn.Inset = layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(9)}
						return btn.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							btn := material.Button(m.theme, &m.coreProcessesClose, "Скрыть")
							btn.Background = colorInput
							btn.Color = colorFg
							btn.TextSize = 13
							btn.Inset = layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(9)}
							return btn.Layout(gtx)
						})
					}),
				)
			}),
		}
		if loading {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Запрос процессов через ps…", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		if errText != "" {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					label := material.Label(m.theme, 13, "Не удалось получить процессы: "+errText)
					label.Color = colorCrit
					label.MaxLines = 3
					return label.Layout(gtx)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		if len(processes) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "На этом ядре сейчас нет процессов.", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		// Table header.
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(0.8, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "PID", 12, colorMuted) }),
					layout.Flexed(0.7, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "CPU %", 12, colorMuted) }),
					layout.Flexed(0.7, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "MEM %", 12, colorMuted) }),
					layout.Flexed(3, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Команда", 12, colorMuted) }),
				)
			})
		}))
		limit := len(processes)
		if limit > 40 {
			limit = 40
		}
		for _, process := range processes[:limit] {
			process := process
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cell := func(value string, weight float32) layout.FlexChild {
						return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 13, value)
							label.Color = colorFg
							label.MaxLines = 1
							return label.Layout(gtx)
						})
					}
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						cell(fmt.Sprintf("%d", process.PID), 0.8),
						cell(fmt.Sprintf("%.1f", process.CPU), 0.7),
						cell(fmt.Sprintf("%.1f", process.Memory), 0.7),
						cell(process.Name, 3),
					)
				})
			}))
		}
		if len(processes) > limit {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, fmt.Sprintf("Показаны первые %d из %d процессов", limit, len(processes)), 12, colorMuted)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
