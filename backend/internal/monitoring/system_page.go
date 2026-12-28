package monitoring

import (
	"context"
	"fmt"
	"image"
	"log"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	xssh "golang.org/x/crypto/ssh"
)

func loadSystemData[T any](m *monitorApp, ctx context.Context, load func(context.Context, *xssh.Client) (T, error)) (T, error) {
	var zero T
	client, err := m.commandClient(m.ctx)
	if err != nil {
		return zero, err
	}
	result, err := load(ctx, client)
	if err == nil {
		return result, nil
	}
	if !m.resetCommandClient(client, err) {
		return result, err
	}
	next, dialErr := m.commandClient(m.ctx)
	if dialErr != nil {
		return result, err
	}
	result, err = load(ctx, next)
	m.resetCommandClient(next, err)
	return result, err
}

func (m *monitorApp) loadSystemProcesses() {
	m.mu.Lock()
	m.systemProcessesGeneration++
	generation := m.systemProcessesGeneration
	m.systemProcessesLoading = true
	m.systemProcessesError = ""
	m.mu.Unlock()
	m.invalidate()
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("system processes panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.systemProcessesGeneration == generation {
					m.systemProcessesLoading = false
					m.systemProcessesLoaded = true
					m.systemProcessesError = fmt.Sprintf("Ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
		}()
		ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
		defer cancel()
		var processes []SystemProcess
		var err error
		processes, err = loadSystemData(m, ctx, fetchSystemProcesses)
		m.mu.Lock()
		if m.systemProcessesGeneration == generation {
			m.systemProcessesLoading = false
			m.systemProcessesLoaded = true
			m.systemProcessesUpdated = time.Now()
			if err != nil {
				m.systemProcesses = nil
				m.systemProcessesError = err.Error()
			} else {
				m.systemProcesses = processes
				m.systemProcessesError = ""
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) loadSystemPorts() {
	m.mu.Lock()
	m.systemPortsGeneration++
	generation := m.systemPortsGeneration
	m.systemPortsLoading = true
	m.systemPortsError = ""
	m.mu.Unlock()
	m.invalidate()
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("system ports panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.systemPortsGeneration == generation {
					m.systemPortsLoading = false
					m.systemPortsLoaded = true
					m.systemPortsError = fmt.Sprintf("Ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
		}()
		ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
		defer cancel()
		var ports []SystemPort
		var err error
		ports, err = loadSystemData(m, ctx, fetchSystemPorts)
		m.mu.Lock()
		if m.systemPortsGeneration == generation {
			m.systemPortsLoading = false
			m.systemPortsLoaded = true
			m.systemPortsUpdated = time.Now()
			if err != nil {
				m.systemPorts = nil
				m.systemPortsError = err.Error()
			} else {
				m.systemPorts = ports
				m.systemPortsError = ""
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) loadSystemTimers() {
	m.mu.Lock()
	m.systemTimersGeneration++
	generation := m.systemTimersGeneration
	m.systemTimersLoading = true
	m.systemTimersError = ""
	m.mu.Unlock()
	m.invalidate()
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("system timers panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.systemTimersGeneration == generation {
					m.systemTimersLoading = false
					m.systemTimersLoaded = true
					m.systemTimersError = fmt.Sprintf("Ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
		}()
		ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
		defer cancel()
		var timers []SystemTimer
		var err error
		timers, err = loadSystemData(m, ctx, fetchSystemTimers)
		m.mu.Lock()
		if m.systemTimersGeneration == generation {
			m.systemTimersLoading = false
			m.systemTimersLoaded = true
			m.systemTimersUpdated = time.Now()
			if err != nil {
				m.systemTimers = nil
				m.systemTimersError = err.Error()
			} else {
				m.systemTimers = timers
				m.systemTimersError = ""
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) loadSystemCurrent(subtab int) {
	switch subtab {
	case systemSubtabPorts:
		m.loadSystemPorts()
	case systemSubtabTimers:
		m.loadSystemTimers()
	default:
		m.loadSystemProcesses()
	}
}

func (m *monitorApp) setSystemCopyStatus(status string) {
	m.mu.Lock()
	m.systemCopyStatus = status
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) copySystemText(gtx layout.Context, textValue, label string) {
	if strings.TrimSpace(textValue) == "" {
		m.setSystemCopyStatus("Нечего копировать")
		return
	}
	writeClipboardWithFallback(gtx, textValue)
	m.setSystemCopyStatus("Скопировано: " + label)
}

func (m *monitorApp) handleSystemCopyShortcut(gtx layout.Context) {
	if !gtx.Focused(&m.systemDetailEditor) {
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
		textValue := m.systemDetailEditor.SelectedText()
		if textValue == "" {
			continue
		}
		writeClipboardWithFallback(gtx, textValue)
		lines := strings.Count(textValue, "\n") + 1
		m.setSystemCopyStatus(fmt.Sprintf("Скопировано: выделенный фрагмент (%d строк, %d симв.)", lines, len([]rune(textValue))))
	}
}

func (m *monitorApp) copySystemDetail(gtx layout.Context) {
	textValue := m.systemDetailEditor.SelectedText()
	kind := "выделенный фрагмент"
	if textValue == "" {
		textValue = m.systemDetailEditor.Text()
		kind = "выбранная строка"
	}
	if strings.TrimSpace(textValue) == "" {
		m.setSystemCopyStatus("Нет данных для копирования")
		return
	}
	writeClipboardWithFallback(gtx, textValue)
	lines := strings.Count(textValue, "\n") + 1
	m.setSystemCopyStatus(fmt.Sprintf("Скопировано: %s (%d строк, %d симв.)", kind, lines, len([]rune(textValue))))
}

func (m *monitorApp) handleSystemSortClicks(gtx layout.Context) {
	for index := range m.systemProcessHeaderClicks {
		if m.systemProcessHeaderClicks[index].Clicked(gtx) {
			if m.systemProcessSort == index {
				m.systemProcessSortDesc = !m.systemProcessSortDesc
			} else {
				m.systemProcessSort = index
				m.systemProcessSortDesc = index == 0 || index == 2 || index == 3 || index == 4
			}
		}
	}
	for index := range m.systemPortHeaderClicks {
		if m.systemPortHeaderClicks[index].Clicked(gtx) {
			if m.systemPortSort == index {
				m.systemPortSortDesc = !m.systemPortSortDesc
			} else {
				m.systemPortSort = index
				m.systemPortSortDesc = false
			}
		}
	}
	for index := range m.systemTimerHeaderClicks {
		if m.systemTimerHeaderClicks[index].Clicked(gtx) {
			if m.systemTimerSort == index {
				m.systemTimerSortDesc = !m.systemTimerSortDesc
			} else {
				m.systemTimerSort = index
				m.systemTimerSortDesc = false
			}
		}
	}
}

func (m *monitorApp) systemSortableHeader(gtx layout.Context, labels []string, weights []float32, clicks []widget.Clickable, sortIndex int, desc bool) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			paintFill(gtx, colorInput, rect)
			border := gtx.Dp(unit.Dp(1))
			if border < 1 {
				border = 1
			}
			paint.FillShape(gtx.Ops, colorBorder, clip.Rect{Min: image.Pt(rect.Min.X, rect.Max.Y-border), Max: image.Pt(rect.Max.X, rect.Max.Y)}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < 1<<30 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(labels))
				for index, text := range labels {
					index := index
					text := text
					weight := float32(1)
					if index < len(weights) {
						weight = weights[index]
					}
					children = append(children, layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
						col := colorMuted
						if index == sortIndex {
							col = colorFg
							if desc {
								text += " ↓"
							} else {
								text += " ↑"
							}
						}
						if index >= len(clicks) {
							return m.label(gtx, text, 12, col)
						}
						return clicks[index].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 12, text)
							label.Color = col
							label.MaxLines = 2
							dims := label.Layout(gtx)
							if dims.Size.X < gtx.Constraints.Min.X {
								dims.Size.X = gtx.Constraints.Min.X
							}
							return dims
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(8))}.Layout(gtx, children...)
			})
		}),
	)
}

func (m *monitorApp) systemTableRow(gtx layout.Context, click *widget.Clickable, cells []string, weights []float32, striped, selected bool, maxLines int) layout.Dimensions {
	return click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				bg := colorCard
				if striped {
					bg = colorRowAlt
				}
				if selected {
					bg = colorInput
				} else if click.Hovered() {
					bg = colorRowAlt
				}
				rect := image.Rectangle{Max: gtx.Constraints.Min}
				paintFill(gtx, bg, rect)
				border := gtx.Dp(unit.Dp(1))
				if border < 1 {
					border = 1
				}
				paint.FillShape(gtx.Ops, colorBorder, clip.Rect{Min: image.Pt(rect.Min.X, rect.Max.Y-border), Max: image.Pt(rect.Max.X, rect.Max.Y)}.Op())
				if selected {
					accent := gtx.Dp(unit.Dp(3))
					if accent < 2 {
						accent = 2
					}
					paint.FillShape(gtx.Ops, colorAccent, clip.Rect{Min: rect.Min, Max: image.Pt(rect.Min.X+accent, rect.Max.Y)}.Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < 1<<30 {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
				}
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					children := make([]layout.FlexChild, 0, len(cells))
					for index, cell := range cells {
						cell := cell
						weight := float32(1)
						if index < len(weights) {
							weight = weights[index]
						}
						children = append(children, layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 13, cell)
							label.Color = colorFg
							if maxLines > 0 {
								label.MaxLines = maxLines
							}
							return label.Layout(gtx)
						}))
					}
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(8))}.Layout(gtx, children...)
				})
			}),
		)
	})
}

func (m *monitorApp) layoutSystem(gtx layout.Context) layout.Dimensions {
	for index := range m.systemSubtabClicks {
		if m.systemSubtabClicks[index].Clicked(gtx) {
			m.mu.Lock()
			m.systemSubtabs = index
			m.systemCopyStatus = ""
			m.mu.Unlock()
		}
	}
	m.handleSystemSortClicks(gtx)
	m.handleSystemCopyShortcut(gtx)
	subtab := m.systemSubtabs
	refreshRequested := m.systemRefreshClick.Clicked(gtx)
	copyRequested := m.systemCopyClick.Clicked(gtx)
	detailCopyRequested := m.systemDetailCopyClick.Clicked(gtx)
	detailSelectAllRequested := m.systemDetailSelectAllClick.Clicked(gtx)

	m.mu.RLock()
	loading := m.systemProcessesLoading
	loaded := m.systemProcessesLoaded
	switch subtab {
	case systemSubtabPorts:
		loading = m.systemPortsLoading
		loaded = m.systemPortsLoaded
	case systemSubtabTimers:
		loading = m.systemTimersLoading
		loaded = m.systemTimersLoaded
	}
	m.mu.RUnlock()
	if refreshRequested || (!loaded && !loading) {
		m.loadSystemCurrent(subtab)
	}

	m.mu.RLock()
	processes := append([]SystemProcess(nil), m.systemProcesses...)
	ports := append([]SystemPort(nil), m.systemPorts...)
	timers := append([]SystemTimer(nil), m.systemTimers...)
	copyStatus := m.systemCopyStatus
	selectedProcessPID := m.systemSelectedProcessPID
	selectedPortKey := m.systemSelectedPortKey
	selectedTimerKey := m.systemSelectedTimerKey
	var errText string
	var updated time.Time
	switch subtab {
	case systemSubtabPorts:
		loading = m.systemPortsLoading
		errText = m.systemPortsError
		updated = m.systemPortsUpdated
	case systemSubtabTimers:
		loading = m.systemTimersLoading
		errText = m.systemTimersError
		updated = m.systemTimersUpdated
	default:
		loading = m.systemProcessesLoading
		errText = m.systemProcessesError
		updated = m.systemProcessesUpdated
	}
	m.mu.RUnlock()

	var headers []string
	var weights []float32
	var hint string
	var emptyText string
	var rows [][]string
	var copyText string
	var detailText string
	var rowMaxLines int
	var processItems []SystemProcess
	var portItems []SystemPort
	var timerItems []SystemTimer

	switch subtab {
	case systemSubtabPorts:
		headers = []string{"Протокол", "Адрес", "Порт", "Состояние", "PID", "Процесс"}
		weights = []float32{0.6, 1.7, 0.5, 0.8, 0.55, 1.7}
		hint = "Фильтр: протокол, адрес, порт, процесс…"
		emptyText = "Слушающих портов не найдено"
		rowMaxLines = 3
		portItems = filterSystemPorts(ports, m.systemPortFilter.Text())
		sortSystemPorts(portItems, m.systemPortSort, m.systemPortSortDesc)
		for _, item := range portItems {
			pid := "—"
			if item.PID > 0 {
				pid = strconv.Itoa(item.PID)
			}
			process := item.Process
			if process == "" {
				process = "—"
			}
			rows = append(rows, []string{item.Protocol, item.Address, strconv.Itoa(item.Port), item.State, pid, process})
			if selectedPortKey != "" && systemPortKey(item) == selectedPortKey {
				detailText = systemPortDetail(item)
			}
		}
		copyText = systemPortsText(portItems)
	case systemSubtabTimers:
		headers = []string{"Тип", "Источник", "Расписание", "Следующий запуск", "Последний запуск", "Команда / запускает"}
		weights = []float32{0.7, 1.5, 1.4, 1.5, 1.5, 2.4}
		hint = "Фильтр: unit, расписание, команда…"
		emptyText = "Таймеры и cron-задачи не найдены"
		rowMaxLines = 0
		timerItems = filterSystemTimers(timers, m.systemTimerFilter.Text())
		sortSystemTimers(timerItems, m.systemTimerSort, m.systemTimerSortDesc)
		for _, item := range timerItems {
			rows = append(rows, []string{item.Kind, item.Source, item.Schedule, item.Next, item.Last, item.Target})
			if selectedTimerKey != "" && systemTimerKey(item) == selectedTimerKey {
				detailText = systemTimerDetail(item)
			}
		}
		copyText = systemTimersText(timerItems)
	default:
		headers = []string{"PID", "Пользователь", "CPU %", "MEM %", "RSS", "Состояние", "Время работы", "Команда"}
		weights = []float32{0.55, 0.8, 0.55, 0.55, 0.75, 0.7, 0.8, 4.5}
		hint = "Фильтр: PID, пользователь, команда…"
		emptyText = "Процессы не найдены"
		rowMaxLines = 3
		processItems = filterSystemProcesses(processes, m.systemProcessFilter.Text())
		sortSystemProcesses(processItems, m.systemProcessSort, m.systemProcessSortDesc)
		for _, item := range processItems {
			rows = append(rows, []string{
				strconv.Itoa(item.PID),
				item.User,
				fmt.Sprintf("%.1f", item.CPU),
				fmt.Sprintf("%.1f", item.Memory),
				formatBytes(float64(item.RSSKB) * 1024),
				item.State,
				item.Elapsed,
				item.Command,
			})
			if selectedProcessPID != 0 && item.PID == selectedProcessPID {
				detailText = systemProcessDetail(item)
			}
		}
		copyText = systemProcessesText(processItems)
	}

	if copyRequested {
		label := "таблицу"
		switch subtab {
		case systemSubtabPorts:
			label = "порты"
		case systemSubtabTimers:
			label = "таймеры"
		default:
			label = "процессы"
		}
		m.copySystemText(gtx, copyText, label)
	}

	var detailLines []string
	if detailText != "" {
		detailLines = strings.Split(detailText, "\n")
	}
	updateLogEditor(&m.systemDetailEditor, &m.systemDetailSource, detailLines, false)
	if detailSelectAllRequested && m.systemDetailEditor.Len() > 0 {
		m.systemDetailEditor.SetCaret(0, m.systemDetailEditor.Len())
	}
	if detailCopyRequested {
		m.copySystemDetail(gtx)
	}
	if len(m.systemRowClicks) != len(rows) {
		m.systemRowClicks = make([]widget.Clickable, len(rows))
	}

	header := func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					status := "Процессы, порты и таймеры"
					statusColor := colorMuted
					if errText != "" {
						status = errText
						statusColor = colorCrit
					} else if loading {
						switch subtab {
						case systemSubtabPorts:
							status = "Запрос listening-портов…"
						case systemSubtabTimers:
							status = "Запрос таймеров и cron…"
						default:
							status = "Измерение процессов (3 с)…"
						}
					} else {
						switch subtab {
						case systemSubtabPorts:
							status = fmt.Sprintf("Сокеты: %d", len(ports))
						case systemSubtabTimers:
							status = fmt.Sprintf("Таймеры и cron: %d", len(timers))
						default:
							status = fmt.Sprintf("Процессы: %d", len(processes))
						}
						if !updated.IsZero() {
							status += " · обновлено " + updated.Format("15:04:05")
						}
					}
					children := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Система", 16, colorFg)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 12, status)
							label.Color = statusColor
							label.MaxLines = 2
							return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
						}),
					}
					if copyStatus != "" {
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, copyStatus, 11, colorAccent)
							})
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.compactButton(gtx, &m.systemCopyClick, "Копировать всё", false)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.compactButton(gtx, &m.systemRefreshClick, "Обновить", false)
					})
				}),
			)
		})
	}

	subtabs := []string{"Процессы", "Порты", "Таймеры"}
	subtabsRow := func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(subtabs))
		for index, title := range subtabs {
			index := index
			title := title
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.optionButton(gtx, &m.systemSubtabClicks[index], title, subtab == index)
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	}

	body := func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{}
			filterRow := func(gtx layout.Context) layout.Dimensions {
				var activeFilter *widget.Editor
				switch subtab {
				case systemSubtabPorts:
					activeFilter = &m.systemPortFilter
				case systemSubtabTimers:
					activeFilter = &m.systemTimerFilter
				default:
					activeFilter = &m.systemProcessFilter
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.editor(gtx, activeFilter, hint)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, fmt.Sprintf("Показано: %d · клик по строке — полный текст", len(rows)), 12, colorMuted)
						})
					}),
				)
			}
			children = append(children, layout.Rigid(filterRow))
			if errText != "" {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						label := material.Label(m.theme, 13, errText)
						label.Color = colorCrit
						label.MaxLines = 3
						return label.Layout(gtx)
					})
				}))
			}
			if len(rows) == 0 {
				if errText == "" {
					message := emptyText
					if loading {
						message = "Загрузка данных…"
					}
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, message, 13, colorMuted)
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}
			children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout))
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				switch subtab {
				case systemSubtabPorts:
					return m.systemSortableHeader(gtx, headers, weights, m.systemPortHeaderClicks[:], m.systemPortSort, m.systemPortSortDesc)
				case systemSubtabTimers:
					return m.systemSortableHeader(gtx, headers, weights, m.systemTimerHeaderClicks[:], m.systemTimerSort, m.systemTimerSortDesc)
				default:
					return m.systemSortableHeader(gtx, headers, weights, m.systemProcessHeaderClicks[:], m.systemProcessSort, m.systemProcessSortDesc)
				}
			}))
			list := &m.systemProcessList
			switch subtab {
			case systemSubtabPorts:
				list = &m.systemPortList
			case systemSubtabTimers:
				list = &m.systemTimerList
			}
			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return list.Layout(gtx, len(rows), func(gtx layout.Context, index int) layout.Dimensions {
					click := &m.systemRowClicks[index]
					selected := false
					switch subtab {
					case systemSubtabPorts:
						selected = selectedPortKey != "" && systemPortKey(portItems[index]) == selectedPortKey
					case systemSubtabTimers:
						selected = selectedTimerKey != "" && systemTimerKey(timerItems[index]) == selectedTimerKey
					default:
						selected = selectedProcessPID != 0 && processItems[index].PID == selectedProcessPID
					}
					if click.Clicked(gtx) {
						switch subtab {
						case systemSubtabPorts:
							key := systemPortKey(portItems[index])
							if m.systemSelectedPortKey == key {
								m.systemSelectedPortKey = ""
							} else {
								m.systemSelectedPortKey = key
							}
						case systemSubtabTimers:
							key := systemTimerKey(timerItems[index])
							if m.systemSelectedTimerKey == key {
								m.systemSelectedTimerKey = ""
							} else {
								m.systemSelectedTimerKey = key
							}
						default:
							pid := processItems[index].PID
							if m.systemSelectedProcessPID == pid {
								m.systemSelectedProcessPID = 0
							} else {
								m.systemSelectedProcessPID = pid
							}
						}
						m.invalidate()
					}
					return m.systemTableRow(gtx, click, rows[index], weights, index%2 == 1, selected, rowMaxLines)
				})
			}))
			if detailText != "" {
				children = append(children, layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout))
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return m.label(gtx, "Выбранная строка — выделение мышью, Ctrl/Cmd+C", 12, colorMuted)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return m.compactButton(gtx, &m.systemDetailSelectAllClick, "Выделить всё", false)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return m.compactButton(gtx, &m.systemDetailCopyClick, "Копировать", true)
									})
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							height := gtx.Dp(unit.Dp(112))
							if gtx.Constraints.Max.X > 0 {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
							}
							gtx.Constraints.Min.Y = height
							gtx.Constraints.Max.Y = height
							return layout.Stack{}.Layout(gtx,
								layout.Expanded(func(gtx layout.Context) layout.Dimensions {
									rect := image.Rectangle{Max: gtx.Constraints.Min}
									paintFill(gtx, colorBg, rect)
									return layout.Dimensions{Size: gtx.Constraints.Min}
								}),
								layout.Stacked(func(gtx layout.Context) layout.Dimensions {
									return layout.UniformInset(unit.Dp(6)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										gtx.Constraints.Min = gtx.Constraints.Max
										style := material.Editor(m.theme, &m.systemDetailEditor, "")
										style.Color = colorFg
										style.TextSize = 13
										style.SelectionColor = colorSelection
										return style.Layout(gtx)
									})
								}),
							)
						}),
					)
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	}

	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(header),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, subtabsRow)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Flexed(1, body),
		)
	})
}
