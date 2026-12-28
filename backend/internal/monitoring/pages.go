package monitoring

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func newLogEditor() widget.Editor {
	return widget.Editor{
		ReadOnly:                    true,
		WrapPolicy:                  text.WrapGraphemes,
		PaintSelectionWhenUnfocused: true,
	}
}

// updateLogEditor rebuilds a read-only editor on a new log version. Gio's Editor keeps undo
// history on every SetText, so a fresh editor per update avoids accumulating copies of a large log
// while lines are streaming.
func updateLogEditor(editor *widget.Editor, source *string, lines []string, follow bool) {
	value := strings.Join(lines, "\n")
	if value == *source {
		return
	}
	start, end := editor.Selection()
	hasSelection := start != end
	next := newLogEditor()
	next.SetText(value)
	length := next.Len()
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	if start > length {
		start = length
	}
	if end > length {
		end = length
	}
	if hasSelection {
		next.SetCaret(start, end)
	} else if follow {
		next.SetCaret(length, length)
	}
	*editor = next
	*source = value
}

func (m *monitorApp) updateServiceLogEditor(lines []string, follow bool) {
	updateLogEditor(&m.serviceLogEditor, &m.serviceLogEditorSource, lines, follow)
}

// writeClipboardWithFallback writes to the OS clipboard directly and falls back to Gio's command
// only if no native tool is available. This keeps copying reliable in the native helper window.
func writeClipboardWithFallback(gtx layout.Context, textValue string) {
	if nativeClipboardWrite(textValue) == nil {
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(textValue))})
}

func (m *monitorApp) setServiceLogActionStatus(status string) {
	m.mu.Lock()
	m.serviceLogActionStatus = status
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) selectAllServiceLog() {
	if m.serviceLogEditor.Len() == 0 {
		m.setServiceLogActionStatus("Нет данных для выделения")
		return
	}
	m.serviceLogEditor.SetCaret(0, m.serviceLogEditor.Len())
	m.setServiceLogActionStatus("Выделен весь лог")
}

func (m *monitorApp) copyServiceLog(gtx layout.Context) {
	textValue := m.serviceLogEditor.SelectedText()
	kind := "выделенный фрагмент"
	if textValue == "" {
		textValue = m.serviceLogEditor.Text()
		kind = "весь лог"
	}
	if textValue == "" {
		m.setServiceLogActionStatus("Нет данных для копирования")
		return
	}
	writeClipboardWithFallback(gtx, textValue)
	lines := strings.Count(textValue, "\n") + 1
	m.setServiceLogActionStatus(fmt.Sprintf("Скопировано: %s (%d строк, %d симв.)", kind, lines, len([]rune(textValue))))
}

// exportServiceLog fetches the selected service log directly from the server and writes it to a
// path chosen in the native save dialog. It never populates or opens a preview first.
func (m *monitorApp) exportServiceLog(unit string, lines int, format string) {
	unit = strings.TrimSpace(unit)
	if unit == "" {
		m.setServiceLogActionStatus("Сначала выберите сервис")
		return
	}
	m.mu.Lock()
	if m.serviceLogExporting {
		m.mu.Unlock()
		return
	}
	m.serviceLogExporting = true
	m.serviceLogActionStatus = "Подготовка выгрузки логов " + unit + "…"
	m.mu.Unlock()
	m.invalidate()

	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("service log export panic: %v\n%s", recovered, debug.Stack())
				m.setServiceLogActionStatus(fmt.Sprintf("Ошибка выгрузки: %v", recovered))
			}
			m.mu.Lock()
			m.serviceLogExporting = false
			m.mu.Unlock()
			m.invalidate()
		}()
		path, err := chooseLogExportPath(defaultLogExportName(unit))
		if err != nil {
			m.setServiceLogActionStatus("Ошибка выбора файла: " + err.Error())
			return
		}
		if strings.TrimSpace(path) == "" {
			m.setServiceLogActionStatus("Выгрузка лога отменена")
			return
		}
		command, err := serviceLogsCommand(unit, format, lines, false)
		if err != nil {
			m.setServiceLogActionStatus("Ошибка выгрузки: " + err.Error())
			return
		}
		m.setServiceLogActionStatus("Получение логов " + unit + "…")
		client, err := m.commandClient(m.ctx)
		if err != nil {
			m.setServiceLogActionStatus("Ошибка подключения: " + err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
		defer cancel()
		output, err := runCommand(ctx, client, command, 32*1024*1024)
		if err != nil {
			if ctx.Err() != nil {
				m.setServiceLogActionStatus("Выгрузка лога прервана")
				return
			}
			detail := strings.TrimSpace(output)
			if detail == "" {
				detail = err.Error()
			}
			m.setServiceLogActionStatus("Ошибка выгрузки: " + detail)
			return
		}
		if err := os.WriteFile(path, []byte(output), 0600); err != nil {
			m.setServiceLogActionStatus("Не удалось сохранить лог: " + err.Error())
			return
		}
		m.setServiceLogActionStatus("Лог сохранён: " + path)
	}()
}

func (m *monitorApp) loadServices() {
	m.mu.Lock()
	if m.servicesLoading {
		m.mu.Unlock()
		return
	}
	m.servicesLoading = true
	m.servicesError = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("services load panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				m.servicesLoading = false
				m.servicesError = fmt.Sprintf("panic: %v", recovered)
				m.mu.Unlock()
				m.invalidate()
			}
		}()
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
		defer cancel()
		client, err := m.commandClient(m.ctx)
		var services []ServiceUnit
		if err == nil {
			services, err = listServices(ctx, client)
		}
		m.mu.Lock()
		m.servicesLoading = false
		if err != nil {
			log.Printf("services load error: %v", err)
			m.servicesError = err.Error()
		} else {
			m.services = services
			m.servicesLoaded = true
			m.servicesError = ""
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) selectService(unit string, index int) {
	m.mu.Lock()
	oldCancel := m.serviceLogCancel
	m.serviceLogGeneration++
	m.serviceLogCancel = nil
	m.serviceLogRunning = false
	m.selectedService = unit
	m.selectedServiceIndex = index
	m.serviceLogLines.SetLines(nil)
	m.serviceLogStatus = ""
	m.serviceLogActionStatus = ""
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	m.invalidate()
}

func (m *monitorApp) loadServiceLogs(unit string, lines int, format string, follow bool) {
	command, err := serviceLogsCommand(unit, format, lines, follow)
	if err != nil {
		m.mu.Lock()
		m.serviceLogStatus = err.Error()
		m.mu.Unlock()
		m.invalidate()
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.mu.Lock()
	oldCancel := m.serviceLogCancel
	m.serviceLogGeneration++
	generation := m.serviceLogGeneration
	m.serviceLogCancel = cancel
	m.serviceLogRunning = true
	m.serviceLogStatus = "Загрузка логов " + unit + "…"
	m.serviceLogActionStatus = ""
	m.serviceLogLines.SetLines(nil)
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	m.invalidate()

	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("service logs panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.serviceLogGeneration == generation {
					m.serviceLogStatus = fmt.Sprintf("Ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
			m.mu.Lock()
			if m.serviceLogGeneration == generation {
				m.serviceLogRunning = false
				m.serviceLogCancel = nil
			}
			m.mu.Unlock()
			m.invalidate()
		}()
		client, err := m.commandClient(m.ctx)
		if err != nil {
			m.mu.Lock()
			if m.serviceLogGeneration == generation {
				m.serviceLogStatus = "Ошибка подключения: " + err.Error()
			}
			m.mu.Unlock()
			return
		}
		if !follow {
			output, err := runCommand(ctx, client, command, 16*1024*1024)
			if ctx.Err() != nil {
				return
			}
			m.mu.Lock()
			if m.serviceLogGeneration == generation {
				if err != nil {
					m.serviceLogStatus = "Ошибка: " + err.Error()
					if strings.TrimSpace(output) != "" {
						m.serviceLogLines.SetLines(strings.Split(strings.TrimRight(output, "\n"), "\n"))
					}
				} else {
					m.serviceLogLines.SetLines(strings.Split(strings.TrimRight(output, "\n"), "\n"))
					m.serviceLogStatus = fmt.Sprintf("Показано строк: %d", m.serviceLogLines.Len())
				}
			}
			m.mu.Unlock()
			m.invalidate()
			return
		}
		m.mu.Lock()
		if m.serviceLogGeneration == generation {
			m.serviceLogStatus = "Поток логов " + unit + "…"
		}
		m.mu.Unlock()
		m.invalidate()
		err = streamLines(ctx, client, command, func(line string) {
			m.mu.Lock()
			if m.serviceLogGeneration == generation {
				m.serviceLogLines.Append(line)
			}
			m.mu.Unlock()
			m.throttledInvalidate()
		})
		m.mu.Lock()
		if m.serviceLogGeneration == generation {
			if ctx.Err() != nil {
				m.serviceLogStatus = "Поток остановлен"
			} else if err != nil {
				m.serviceLogStatus = "Ошибка: " + err.Error()
			} else {
				m.serviceLogStatus = "Поток завершён"
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) stopServiceLogs() {
	m.mu.Lock()
	cancel := m.serviceLogCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *monitorApp) handleServiceCopyShortcut(gtx layout.Context) {
	if !gtx.Focused(&m.serviceLogEditor) {
		return
	}
	for {
		event, ok := gtx.Event(key.Filter{Name: "C", Required: key.ModShortcut})
		if !ok {
			break
		}
		keyEvent, ok := event.(key.Event)
		if !ok || keyEvent.State != key.Press {
			continue
		}
		textValue := m.serviceLogEditor.SelectedText()
		if textValue == "" {
			continue
		}
		writeClipboardWithFallback(gtx, textValue)
		lines := strings.Count(textValue, "\n") + 1
		m.setServiceLogActionStatus(fmt.Sprintf("Скопировано: выделенный фрагмент (%d строк, %d симв.)", lines, len([]rune(textValue))))
	}
}

func (m *monitorApp) layoutServices(gtx layout.Context) layout.Dimensions {
	if m.servicesRefreshClick.Clicked(gtx) {
		go m.loadServices()
	}
	if m.serviceLoadClick.Clicked(gtx) {
		m.mu.RLock()
		unit := m.selectedService
		lines := m.serviceLines
		format := m.serviceFormat
		m.mu.RUnlock()
		if unit != "" {
			m.loadServiceLogs(unit, lines, format, m.serviceFollow.Value)
		}
	}
	if m.serviceStopClick.Clicked(gtx) {
		m.stopServiceLogs()
	}
	m.handleServiceCopyShortcut(gtx)

	m.mu.RLock()
	loading := m.servicesLoading
	services := append([]ServiceUnit(nil), m.services...)
	servicesError := m.servicesError
	selected := m.selectedService
	selectedLines := m.serviceLines
	selectedFormat := m.serviceFormat
	running := m.serviceLogRunning
	logStatus := m.serviceLogStatus
	logCount := len(m.serviceLogLines.Visible())
	logVersion := m.serviceLogLines.version
	m.mu.RUnlock()
	if logVersion != m.serviceLogEditorVersion {
		m.mu.RLock()
		lines := append([]string(nil), m.serviceLogLines.Visible()...)
		m.mu.RUnlock()
		m.updateServiceLogEditor(lines, running && m.serviceFollow.Value)
		m.serviceLogEditorVersion = logVersion
	}
	if m.serviceLogSelectAllClick.Clicked(gtx) {
		m.selectAllServiceLog()
	}
	if m.serviceLogCopyClick.Clicked(gtx) {
		m.copyServiceLog(gtx)
	}
	if m.serviceLogExportClick.Clicked(gtx) {
		m.exportServiceLog(selected, selectedLines, selectedFormat)
	}
	m.mu.RLock()
	actionStatus := m.serviceLogActionStatus
	m.mu.RUnlock()
	if len(m.serviceClicks) < len(services) {
		m.serviceClicks = make([]widget.Clickable, len(services))
	}
	filter := strings.ToLower(strings.TrimSpace(m.serviceFilter.Text()))
	filtered := make([]ServiceUnit, 0, len(services))
	originalIndex := make([]int, 0, len(services))
	for index, service := range services {
		if filter != "" && !strings.Contains(strings.ToLower(service.Unit+" "+service.Description), filter) {
			continue
		}
		filtered = append(filtered, service)
		originalIndex = append(originalIndex, index)
	}

	// Toolbar above the two columns: filter + refresh.
	header := func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.serviceFilter, "Фильтр сервисов по имени или описанию…")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						btn := material.Button(m.theme, &m.servicesRefreshClick, "Обновить list-units")
						btn.Background = colorCard
						btn.Color = colorFg
						return btn.Layout(gtx)
					})
				}),
			)
		})
	}

	body := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			// Left column: services list.
			layout.Flexed(0.36, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
						if loading && len(services) == 0 {
							return m.label(gtx, "Запрос systemctl list-units…", 14, colorMuted)
						}
						if servicesError != "" && len(services) == 0 {
							return m.label(gtx, "Не удалось получить список сервисов: "+servicesError, 14, colorCrit)
						}
						if len(services) == 0 {
							return m.label(gtx, "Сервисы не найдены.", 14, colorMuted)
						}
						return m.servicesList.Layout(gtx, len(filtered), func(gtx layout.Context, item int) layout.Dimensions {
							service := filtered[item]
							index := originalIndex[item]
							if index < len(m.serviceClicks) && m.serviceClicks[index].Clicked(gtx) {
								if service.Unit != selected {
									m.selectService(service.Unit, index)
								}
							}
							active := service.Unit == selected
							return layout.Stack{Alignment: layout.W}.Layout(gtx,
								layout.Stacked(func(gtx layout.Context) layout.Dimensions {
									return material.Clickable(gtx, &m.serviceClicks[index], func(gtx layout.Context) layout.Dimensions {
										textColor := colorFg
										if active {
											textColor = colorAccent
										}
										return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(4), Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													label := material.Label(m.theme, 14, service.Unit)
													label.Color = textColor
													label.MaxLines = 1
													return label.Layout(gtx)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													label := material.Label(m.theme, 12, service.Active+"/"+service.Sub+" · "+service.Description)
													label.Color = colorMuted
													label.MaxLines = 1
													return label.Layout(gtx)
												}),
											)
										})
									})
								}),
							)
						})
					})
				})
			}),
			// Right column: options and log output.
			layout.Flexed(0.64, func(gtx layout.Context) layout.Dimensions {
				return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							title := "Выберите сервис из списка"
							if selected != "" {
								title = "Сервис: " + selected
							}
							return m.label(gtx, title, 16, colorFg)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Сколько строк:", 13, colorMuted)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							children := make([]layout.FlexChild, 0, len(serviceLineOptions))
							for index, option := range serviceLineOptions {
								index := index
								option := option
								children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if m.serviceLinesClicks[index].Clicked(gtx) {
										m.mu.Lock()
										m.serviceLines = option
										m.mu.Unlock()
									}
									return m.optionButton(gtx, &m.serviceLinesClicks[index], fmt.Sprintf("%d", option), selectedLines == option)
								}))
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Формат journalctl:", 13, colorMuted)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							children := make([]layout.FlexChild, 0, len(serviceFormatOptions))
							for index, option := range serviceFormatOptions {
								index := index
								option := option
								children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if m.serviceFormatClicks[index].Clicked(gtx) {
										m.mu.Lock()
										m.serviceFormat = option
										m.mu.Unlock()
									}
									return m.optionButton(gtx, &m.serviceFormatClicks[index], option, selectedFormat == option)
								}))
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								m.serviceFollow.Update(gtx)
								return material.CheckBox(m.theme, &m.serviceFollow, "Следить за логами (journalctl -f)").Layout(gtx)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									btn := material.Button(m.theme, &m.serviceLoadClick, "Показать логи")
									btn.Background = colorAccent
									btn.Color = colorBg
									return btn.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										btn := material.Button(m.theme, &m.serviceStopClick, "Остановить")
										btn.Background = colorCard
										btn.Color = colorFg
										return btn.Layout(gtx)
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										status := logStatus
										if running && status == "" {
											status = "Поток активен"
										}
										return m.label(gtx, status, 13, colorMuted)
									})
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return m.compactButton(gtx, &m.serviceLogSelectAllClick, "Выделить всё", false)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return m.compactButton(gtx, &m.serviceLogCopyClick, "Копировать", false)
										})
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return m.compactButton(gtx, &m.serviceLogExportClick, "Выгрузить в файл", true)
										})
									}),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											hint := actionStatus
											if hint == "" {
												hint = "Выделение — мышью, прокрутка — колесом, Ctrl/Cmd+C"
											}
											label := material.Label(m.theme, 12, hint)
											label.Color = colorMuted
											label.MaxLines = 1
											return label.Layout(gtx)
										})
									}),
								)
							})
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Stack{}.Layout(gtx,
								layout.Expanded(func(gtx layout.Context) layout.Dimensions {
									rect := image.Rectangle{Max: gtx.Constraints.Max}
									paintFill(gtx, colorBg, rect)
									return layout.Dimensions{Size: gtx.Constraints.Max}
								}),
								layout.Stacked(func(gtx layout.Context) layout.Dimensions {
									if logCount == 0 {
										return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											return m.label(gtx, "Логи не загружены — нажмите «Показать логи»", 14, colorMuted)
										})
									}
									return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min = gtx.Constraints.Max
										style := material.Editor(m.theme, &m.serviceLogEditor, "")
										style.Color = colorFg
										style.TextSize = 13
										style.SelectionColor = colorSelection
										return style.Layout(gtx)
									})
								}),
							)
						}),
					)
				})
			}),
		)
	}
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(header),
			layout.Flexed(1, body),
		)
	})
}

func paintFill(gtx layout.Context, col color.NRGBA, rect image.Rectangle) {
	if rect.Max.X <= rect.Min.X || rect.Max.Y <= rect.Min.Y {
		return
	}
	clipRRectFill(gtx, rect, col)
}

func clipRRectFill(gtx layout.Context, rect image.Rectangle, col color.NRGBA) {
	if rect.Max.X <= rect.Min.X || rect.Max.Y <= rect.Min.Y {
		return
	}
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(rect, gtx.Dp(unit.Dp(5))).Op(gtx.Ops))
}

func (m *monitorApp) compactButton(gtx layout.Context, click *widget.Clickable, label string, accent bool) layout.Dimensions {
	btn := material.Button(m.theme, click, label)
	if accent {
		btn.Background = colorAccent
		btn.Color = colorBg
	} else {
		btn.Background = colorInput
		btn.Color = colorFg
	}
	btn.TextSize = 13
	btn.Inset = layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(9), Right: unit.Dp(9)}
	return btn.Layout(gtx)
}

func (m *monitorApp) pillButton(gtx layout.Context, click *widget.Clickable, label string, active bool, textSize unit.Sp, padding layout.Inset, inactiveBg, hoverBg, activeBg color.NRGBA) layout.Dimensions {
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		background := inactiveBg
		textColor := colorMuted
		if active {
			background = activeBg
			textColor = colorBg
		} else if click.Hovered() {
			background = hoverBg
			textColor = colorFg
		}
		macro := op.Record(gtx.Ops)
		dims := padding.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.label(gtx, label, textSize, textColor)
		})
		call := macro.Stop()
		if dims.Size.X > 0 && dims.Size.Y > 0 && background.A > 0 {
			rect := image.Rectangle{Max: dims.Size}
			radius := dims.Size.Y / 2
			paint.FillShape(gtx.Ops, background, clip.UniformRRect(rect, radius).Op(gtx.Ops))
		}
		call.Add(gtx.Ops)
		return dims
	})
}

func (m *monitorApp) optionButton(gtx layout.Context, click *widget.Clickable, label string, active bool) layout.Dimensions {
	return layout.Inset{Right: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return m.pillButton(gtx, click, label, active, 13,
			layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)},
			colorInput, colorBorder, colorAccent)
	})
}

func (m *monitorApp) compactOptionButton(gtx layout.Context, click *widget.Clickable, label string, active bool) layout.Dimensions {
	return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return m.pillButton(gtx, click, label, active, 12,
			layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(7), Right: unit.Dp(7)},
			colorInput, colorBorder, colorAccent)
	})
}

func (m *monitorApp) layoutTools(gtx layout.Context) layout.Dimensions {
	tools := []string{"tcpdump", "tail", "grep"}
	for index, title := range tools {
		index := index
		title := title
		_ = title
		if m.toolTabClicks[index].Clicked(gtx) {
			m.activeToolTab(index)
		}
	}
	if m.toolStartClick.Clicked(gtx) {
		m.startCurrentTool()
	}
	if m.toolStopClick.Clicked(gtx) {
		m.stopCurrentTool()
	}
	m.mu.RLock()
	output := append([]string(nil), m.toolOutput.Visible()...)
	running := m.toolRunning
	status := m.toolStatus
	m.mu.RUnlock()

	controls := func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, 4)
		for index, title := range tools {
			index := index
			title := title
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.optionButton(gtx, &m.toolTabClicks[index], title, m.toolTabs == index)
			}))
		}
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
	}

	var fields layout.Widget
	switch m.toolTabs {
	case 0:
		fields = func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Интерфейс (можно пусто для интерфейса по умолчанию):", 13, colorMuted)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.tcpdumpIface, "eth0")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "BPF-фильтр (например, tcp port 22 or icmp):", 13, colorMuted)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.tcpdumpFilter, "tcp port 22")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Пакетов:", 13, colorMuted)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.editor(gtx, &m.tcpdumpPackets, "100")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								m.tcpdumpSudo.Update(gtx)
								return material.CheckBox(m.theme, &m.tcpdumpSudo, "через sudo -n").Layout(gtx)
							})
						}),
					)
				}),
			)
		}
	case 1:
		fields = func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Путь к файлу на сервере:", 13, colorMuted)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.tailPath, "/var/log/syslog")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					m.tailFollow.Update(gtx)
					return material.CheckBox(m.theme, &m.tailFollow, "Следить за файлом (tail -f)").Layout(gtx)
				}),
			)
		}
	case 2:
		fields = func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Путь к файлу на сервере:", 13, colorMuted)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.grepPath, "/var/log/syslog")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Шаблон:", 13, colorMuted)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.grepPattern, "error|fail")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							m.grepIgnoreCase.Update(gtx)
							return material.CheckBox(m.theme, &m.grepIgnoreCase, "без учёта регистра").Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								m.grepFixed.Update(gtx)
								return material.CheckBox(m.theme, &m.grepFixed, "фиксированная строка (-F)").Layout(gtx)
							})
						}),
					)
				}),
			)
		}
	}

	editorLine := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Строк/совпадений:", 13, colorMuted)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.editor(gtx, &m.toolLines, "300")
			}),
		)
	}

	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(controls),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(fields),
						layout.Rigid(editorLine),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									btn := material.Button(m.theme, &m.toolStartClick, "Запустить")
									btn.Background = colorAccent
									btn.Color = colorBg
									return btn.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										btn := material.Button(m.theme, &m.toolStopClick, "Остановить")
										btn.Background = colorCard
										btn.Color = colorFg
										return btn.Layout(gtx)
									})
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										text := status
										if running {
											text += " · выполняется"
										}
										return m.label(gtx, text, 13, colorMuted)
									})
								}),
							)
						}),
					)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(output) == 0 {
						return m.label(gtx, "Вывод инструмента появится здесь", 14, colorMuted)
					}
					return m.toolList.Layout(gtx, len(output), func(gtx layout.Context, index int) layout.Dimensions {
						label := material.Label(m.theme, 13, output[index])
						label.Color = colorFg
						label.MaxLines = 1
						return label.Layout(gtx)
					})
				})
			}),
		)
	})
}

func (m *monitorApp) activeToolTab(index int) {
	m.toolTabs = index
}

func (m *monitorApp) startCurrentTool() {
	m.mu.RLock()
	tool := "tcpdump"
	switch m.toolTabs {
	case 1:
		tool = "tail"
	case 2:
		tool = "grep"
	}
	lines := parseIntDefault(m.toolLines.Text(), 300)
	packets := parseIntDefault(m.tcpdumpPackets.Text(), 100)
	request := ToolRequest{
		Tool:        tool,
		Path:        "",
		Pattern:     m.grepPattern.Text(),
		Interface:   strings.TrimSpace(m.tcpdumpIface.Text()),
		Filter:      strings.TrimSpace(m.tcpdumpFilter.Text()),
		Lines:       lines,
		MaxPackets:  packets,
		Follow:      m.tailFollow.Value,
		IgnoreCase:  m.grepIgnoreCase.Value,
		FixedString: m.grepFixed.Value,
		UseSudo:     m.tcpdumpSudo.Value,
	}
	switch tool {
	case "tail":
		request.Path = strings.TrimSpace(m.tailPath.Text())
	case "grep":
		request.Path = strings.TrimSpace(m.grepPath.Text())
	}
	m.mu.RUnlock()
	command, err := buildToolCommand(request)
	if err != nil {
		m.mu.Lock()
		m.toolStatus = err.Error()
		m.mu.Unlock()
		m.invalidate()
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.mu.Lock()
	oldCancel := m.toolCancel
	m.toolCancel = cancel
	m.toolRunning = true
	m.toolKind = tool
	m.toolOutput.SetLines(nil)
	m.toolStatus = "Запуск " + tool + "…"
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	m.invalidate()

	go func() {
		defer func() {
			m.mu.Lock()
			if m.toolCancel != nil {
				m.toolRunning = false
				m.toolCancel = nil
			}
			m.mu.Unlock()
			m.invalidate()
		}()
		client, err := m.commandClient(m.ctx)
		if err != nil {
			m.mu.Lock()
			m.toolStatus = "Ошибка подключения: " + err.Error()
			m.mu.Unlock()
			return
		}
		m.mu.Lock()
		m.toolStatus = "Выполняется " + tool + "…"
		m.mu.Unlock()
		m.invalidate()
		err = streamLines(ctx, client, command, func(line string) {
			m.mu.Lock()
			m.toolOutput.Append(line)
			m.mu.Unlock()
			m.throttledInvalidate()
		})
		m.mu.Lock()
		if ctx.Err() != nil {
			m.toolStatus = tool + " остановлен"
		} else if err != nil {
			m.toolStatus = "Ошибка: " + err.Error()
		} else {
			m.toolStatus = tool + " завершён"
		}
		m.mu.Unlock()
	}()
}

func (m *monitorApp) stopCurrentTool() {
	m.mu.Lock()
	cancel := m.toolCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func parseIntDefault(value string, fallback int) int {
	var number int
	if _, err := fmt.Sscanf(strings.TrimSpace(value), "%d", &number); err != nil {
		return fallback
	}
	return number
}
