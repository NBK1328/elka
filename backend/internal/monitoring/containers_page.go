package monitoring

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// containerHistoryLimit is 30 minutes at the 3-second poll interval. The history is kept for
// every running container, so a compact window bounds memory on hosts with many containers.
const containerHistoryLimit = 600

var containerTailOptions = []int{100, 300, 1000, 5000, 10000}

func (m *monitorApp) ensureContainersStarted() {
	m.mu.Lock()
	if m.containersStarted {
		m.mu.Unlock()
		return
	}
	m.containersStarted = true
	m.containerGeneration++
	generation := m.containerGeneration
	ctx, cancel := context.WithCancel(m.ctx)
	m.containerCancel = cancel
	m.containersLoading = true
	m.containersError = ""
	m.mu.Unlock()
	m.invalidate()
	go m.runContainers(ctx, generation)
}

func (m *monitorApp) restartContainers() {
	m.mu.Lock()
	oldCancel := m.containerCancel
	m.containerCancel = nil
	m.containerGeneration++
	generation := m.containerGeneration
	ctx, cancel := context.WithCancel(m.ctx)
	m.containerCancel = cancel
	m.containersStarted = true
	m.containersLoading = true
	m.containersError = ""
	m.containersLoaded = false
	m.containerCopyStatus = ""
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	m.invalidate()
	go m.runContainers(ctx, generation)
}

func (m *monitorApp) finishContainersError(generation int, message string) {
	m.mu.Lock()
	if m.containerGeneration == generation {
		m.containersLoading = false
		m.containersLoaded = true
		m.containersError = message
	}
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) runContainers(ctx context.Context, generation int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("containers poll panic: %v\n%s", recovered, debug.Stack())
			m.finishContainersError(generation, fmt.Sprintf("ошибка опроса контейнеров: %v", recovered))
		}
	}()
	client, err := m.commandClient(m.ctx)
	if err != nil {
		m.finishContainersError(generation, "Ошибка подключения: "+err.Error())
		return
	}
	detectCtx, detectCancel := context.WithTimeout(ctx, 30*time.Second)
	runtime, message := detectContainerRuntime(detectCtx, client)
	detectCancel()
	if ctx.Err() != nil {
		return
	}
	if !runtime.available() {
		m.mu.Lock()
		if m.containerGeneration == generation {
			m.containerRuntime = ContainerRuntime{}
			m.containers = nil
			m.composeProjects = nil
			m.swarmServices = nil
			m.swarmNodes = nil
			m.swarmStacks = nil
			m.containersError = message
			m.containersLoading = false
			m.containersLoaded = true
			m.containerLastUpdate = time.Now()
		}
		m.mu.Unlock()
		m.invalidate()
		return
	}
	m.mu.Lock()
	if m.containerGeneration == generation {
		m.containerRuntime = runtime
		m.containersError = ""
	}
	m.mu.Unlock()
	m.invalidate()

	for {
		m.mu.RLock()
		selectedID := m.selectedContainerID
		m.mu.RUnlock()
		snapshot, pollErr := pollContainerRuntime(ctx, client, runtime, selectedID)
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		m.mu.Lock()
		if m.containerGeneration != generation {
			m.mu.Unlock()
			return
		}
		m.containersLoading = false
		m.containersLoaded = true
		m.containerRuntime = runtime
		m.containerLastUpdate = now
		if pollErr != nil {
			m.containersError = pollErr.Error()
		} else {
			m.containersError = ""
			m.applyContainerStatsLocked(snapshot.Containers, now)
			m.containers = snapshot.Containers
			if snapshot.SelectedDetails.ID != "" && snapshot.SelectedDetails.ID == m.selectedContainerID {
				m.selectedContainerDetails = snapshot.SelectedDetails
			}
			m.composeProjects = snapshot.Compose
			m.swarmServices = snapshot.SwarmServices
			m.swarmNodes = snapshot.SwarmNodes
			m.swarmStacks = snapshot.SwarmStacks
		}
		m.mu.Unlock()
		m.invalidate()
		select {
		case <-ctx.Done():
			return
		case <-m.containerKick:
		case <-time.After(containerPollInterval):
		}
	}
}

func (m *monitorApp) applyContainerStatsLocked(containers []Container, now time.Time) {
	if m.containerHistory == nil {
		m.containerHistory = make(map[string][]ContainerSample)
	}
	if m.containerPrevCounters == nil {
		m.containerPrevCounters = make(map[string]containerCounters)
	}
	active := make(map[string]bool, len(containers))
	for index := range containers {
		container := &containers[index]
		active[container.ID] = true
		if !container.HasStats {
			continue
		}
		previous := m.containerPrevCounters[container.ID]
		if previous.valid {
			if seconds := now.Sub(previous.at).Seconds(); seconds > 0 {
				container.NetRxPerSec = nonNegative((container.NetRxTotal - previous.rx) / seconds)
				container.NetTxPerSec = nonNegative((container.NetTxTotal - previous.tx) / seconds)
				container.BlockReadPerSec = nonNegative((container.BlockReadTotal - previous.blockRead) / seconds)
				container.BlockWritePerSec = nonNegative((container.BlockWriteTotal - previous.blockWr) / seconds)
			}
		}
		m.containerPrevCounters[container.ID] = containerCounters{
			at:        now,
			rx:        container.NetRxTotal,
			tx:        container.NetTxTotal,
			blockRead: container.BlockReadTotal,
			blockWr:   container.BlockWriteTotal,
			valid:     true,
		}
		sample := ContainerSample{
			Timestamp:        now.UnixMilli(),
			CPU:              container.CPU,
			MemBytes:         container.MemBytes,
			MemPercent:       container.MemPercent,
			NetRxPerSec:      container.NetRxPerSec,
			NetTxPerSec:      container.NetTxPerSec,
			BlockReadPerSec:  container.BlockReadPerSec,
			BlockWritePerSec: container.BlockWritePerSec,
		}
		history := m.containerHistory[container.ID]
		if len(history) < containerHistoryLimit {
			history = append(history, sample)
		} else {
			copy(history, history[1:])
			history[len(history)-1] = sample
		}
		m.containerHistory[container.ID] = history
	}
	for id := range m.containerHistory {
		if !active[id] {
			delete(m.containerHistory, id)
			delete(m.containerPrevCounters, id)
		}
	}
}

func (m *monitorApp) selectContainer(id, name string) {
	m.mu.Lock()
	oldCancel := m.containerLogCancel
	m.selectedContainerID = id
	m.selectedContainerName = name
	m.containerLogGeneration++
	m.containerLogCancel = nil
	m.containerLogRunning = false
	m.containerLogLines.SetLines(nil)
	m.containerLogStatus = ""
	m.containerLogActionStatus = ""
	m.containerCopyStatus = ""
	m.selectedContainerDetails = ContainerDetails{}
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	if m.containerKick != nil {
		select {
		case m.containerKick <- struct{}{}:
		default:
		}
	}
	m.invalidate()
}

func (m *monitorApp) loadContainerLogs(containerID, name string, tail int, follow bool) {
	m.mu.RLock()
	runtime := m.containerRuntime
	m.mu.RUnlock()
	command, err := containerLogsCommand(runtime, containerID, tail, follow)
	if err != nil {
		m.setContainerLogActionStatus("Ошибка: " + err.Error())
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.mu.Lock()
	oldCancel := m.containerLogCancel
	m.containerLogGeneration++
	generation := m.containerLogGeneration
	m.containerLogCancel = cancel
	m.containerLogRunning = true
	m.containerLogStatus = fmt.Sprintf("Загрузка логов %s…", name)
	m.containerLogActionStatus = ""
	m.containerLogLines.SetLines(nil)
	m.mu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}
	m.invalidate()

	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("container logs panic: %v\n%s", recovered, debug.Stack())
				m.mu.Lock()
				if m.containerLogGeneration == generation {
					m.containerLogStatus = fmt.Sprintf("Ошибка: %v", recovered)
				}
				m.mu.Unlock()
				m.invalidate()
			}
			m.mu.Lock()
			if m.containerLogGeneration == generation {
				m.containerLogRunning = false
				m.containerLogCancel = nil
			}
			m.mu.Unlock()
			m.invalidate()
		}()
		client, err := m.commandClient(m.ctx)
		if err != nil {
			m.mu.Lock()
			if m.containerLogGeneration == generation {
				m.containerLogStatus = "Ошибка подключения: " + err.Error()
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
			if m.containerLogGeneration == generation {
				if err != nil {
					m.containerLogStatus = "Ошибка: " + err.Error()
					if strings.TrimSpace(output) != "" {
						m.containerLogLines.SetLines(strings.Split(strings.TrimRight(output, "\n"), "\n"))
					}
				} else {
					m.containerLogLines.SetLines(strings.Split(strings.TrimRight(output, "\n"), "\n"))
					m.containerLogStatus = fmt.Sprintf("Показано строк: %d", m.containerLogLines.Len())
				}
			}
			m.mu.Unlock()
			m.invalidate()
			return
		}
		m.mu.Lock()
		if m.containerLogGeneration == generation {
			m.containerLogStatus = "Поток логов " + name + "…"
		}
		m.mu.Unlock()
		m.invalidate()
		err = streamLines(ctx, client, command, func(line string) {
			m.mu.Lock()
			if m.containerLogGeneration == generation {
				m.containerLogLines.Append(line)
			}
			m.mu.Unlock()
			m.throttledInvalidate()
		})
		m.mu.Lock()
		if m.containerLogGeneration == generation {
			if ctx.Err() != nil {
				m.containerLogStatus = "Поток остановлен"
			} else if err != nil {
				m.containerLogStatus = "Ошибка: " + err.Error()
			} else {
				m.containerLogStatus = "Поток завершён"
			}
		}
		m.mu.Unlock()
		m.invalidate()
	}()
}

func (m *monitorApp) stopContainerLogs() {
	m.mu.Lock()
	cancel := m.containerLogCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *monitorApp) setContainerLogActionStatus(status string) {
	m.mu.Lock()
	m.containerLogActionStatus = status
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) copyContainerText(gtx layout.Context, textValue, label string) {
	if strings.TrimSpace(textValue) == "" {
		m.mu.Lock()
		m.containerCopyStatus = "Нечего копировать"
		m.mu.Unlock()
		m.invalidate()
		return
	}
	writeClipboardWithFallback(gtx, textValue)
	m.mu.Lock()
	m.containerCopyStatus = "Скопировано: " + label
	m.mu.Unlock()
	m.invalidate()
}

func (m *monitorApp) containerTableRow(gtx layout.Context, cells []string, weights []float32, header, striped bool) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			bg := colorCard
			if header {
				bg = colorInput
			} else if striped {
				bg = colorRowAlt
			}
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			paintFill(gtx, bg, rect)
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
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(cells))
				for index, cell := range cells {
					index := index
					cell := cell
					weight := float32(1)
					if index < len(weights) {
						weight = weights[index]
					}
					children = append(children, layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
						size := unit.Sp(13)
						col := colorFg
						if header {
							size = 12
							col = colorMuted
						}
						label := material.Label(m.theme, size, cell)
						label.Color = col
						label.MaxLines = 2
						return label.Layout(gtx)
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(8))}.Layout(gtx, children...)
			})
		}),
	)
}

func (m *monitorApp) selectAllContainerLog() {
	if m.containerLogEditor.Len() == 0 {
		m.setContainerLogActionStatus("Нет данных для выделения")
		return
	}
	m.containerLogEditor.SetCaret(0, m.containerLogEditor.Len())
	m.setContainerLogActionStatus("Выделен весь лог")
}

func (m *monitorApp) copyContainerLog(gtx layout.Context) {
	textValue := m.containerLogEditor.SelectedText()
	kind := "выделенный фрагмент"
	if textValue == "" {
		textValue = m.containerLogEditor.Text()
		kind = "весь лог"
	}
	if textValue == "" {
		m.setContainerLogActionStatus("Нет данных для копирования")
		return
	}
	writeClipboardWithFallback(gtx, textValue)
	lines := strings.Count(textValue, "\n") + 1
	m.setContainerLogActionStatus(fmt.Sprintf("Скопировано: %s (%d строк, %d симв.)", kind, lines, len([]rune(textValue))))
}

func (m *monitorApp) exportContainerLog(containerID, name string, tail int) {
	if strings.TrimSpace(containerID) == "" {
		m.setContainerLogActionStatus("Сначала выберите контейнер")
		return
	}
	m.mu.RLock()
	runtime := m.containerRuntime
	m.mu.RUnlock()
	command, err := containerLogsCommand(runtime, containerID, tail, false)
	if err != nil {
		m.setContainerLogActionStatus("Ошибка выгрузки: " + err.Error())
		return
	}
	m.mu.Lock()
	if m.containerLogExporting {
		m.mu.Unlock()
		return
	}
	m.containerLogExporting = true
	m.containerLogActionStatus = "Подготовка выгрузки логов контейнера…"
	m.mu.Unlock()
	m.invalidate()

	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("container log export panic: %v\n%s", recovered, debug.Stack())
				m.setContainerLogActionStatus(fmt.Sprintf("Ошибка выгрузки: %v", recovered))
			}
			m.mu.Lock()
			m.containerLogExporting = false
			m.mu.Unlock()
			m.invalidate()
		}()
		path, err := chooseLogExportPath(defaultContainerLogExportName(containerID, name))
		if err != nil {
			m.setContainerLogActionStatus("Ошибка выбора файла: " + err.Error())
			return
		}
		if strings.TrimSpace(path) == "" {
			m.setContainerLogActionStatus("Выгрузка лога отменена")
			return
		}
		m.setContainerLogActionStatus("Получение логов контейнера…")
		client, err := m.commandClient(m.ctx)
		if err != nil {
			m.setContainerLogActionStatus("Ошибка подключения: " + err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(m.ctx, 2*time.Minute)
		defer cancel()
		output, err := runCommand(ctx, client, command, 32*1024*1024)
		if err != nil {
			if ctx.Err() != nil {
				m.setContainerLogActionStatus("Выгрузка лога прервана")
				return
			}
			detail := strings.TrimSpace(output)
			if detail == "" {
				detail = err.Error()
			}
			m.setContainerLogActionStatus("Ошибка выгрузки: " + detail)
			return
		}
		if err := os.WriteFile(path, []byte(output), 0600); err != nil {
			m.setContainerLogActionStatus("Не удалось сохранить лог: " + err.Error())
			return
		}
		m.setContainerLogActionStatus("Лог сохранён: " + path)
	}()
}

// ---------------------------------------------------------------------------
// Containers page layout
// ---------------------------------------------------------------------------

func (m *monitorApp) handleContainerCopyShortcut(gtx layout.Context) {
	if !gtx.Focused(&m.containerLogEditor) {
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
		textValue := m.containerLogEditor.SelectedText()
		if textValue == "" {
			continue
		}
		writeClipboardWithFallback(gtx, textValue)
		lines := strings.Count(textValue, "\n") + 1
		m.setContainerLogActionStatus(fmt.Sprintf("Скопировано: выделенный фрагмент (%d строк, %d симв.)", lines, len([]rune(textValue))))
	}
}

func (m *monitorApp) layoutContainers(gtx layout.Context) layout.Dimensions {
	if m.containerRefreshClick.Clicked(gtx) {
		m.restartContainers()
	}
	for index := 0; index < len(m.containerSubtabClicks); index++ {
		if m.containerSubtabClicks[index].Clicked(gtx) {
			m.mu.Lock()
			m.containerSubtabs = index
			m.containerCopyStatus = ""
			m.mu.Unlock()
		}
	}
	for index, option := range containerTailOptions {
		if m.containerLogTailClicks[index].Clicked(gtx) {
			m.mu.Lock()
			m.containerLogTail = option
			m.mu.Unlock()
		}
	}
	m.ensureContainersStarted()

	m.mu.RLock()
	loading := m.containersLoading
	loaded := m.containersLoaded
	errorText := m.containersError
	runtime := m.containerRuntime
	containers := append([]Container(nil), m.containers...)
	compose := append([]ComposeProject(nil), m.composeProjects...)
	swarmServices := append([]SwarmService(nil), m.swarmServices...)
	swarmNodes := append([]SwarmNode(nil), m.swarmNodes...)
	swarmStacks := append([]SwarmStack(nil), m.swarmStacks...)
	selectedID := m.selectedContainerID
	selectedName := m.selectedContainerName
	details := m.selectedContainerDetails
	lastUpdate := m.containerLastUpdate
	logStatus := m.containerLogStatus
	logActionStatus := m.containerLogActionStatus
	logRunning := m.containerLogRunning
	logCount := len(m.containerLogLines.Visible())
	logVersion := m.containerLogLines.version
	logTail := m.containerLogTail
	history := append([]ContainerSample(nil), m.containerHistory[selectedID]...)
	subtab := m.containerSubtabs
	copyStatus := m.containerCopyStatus
	m.mu.RUnlock()
	var selectedContainer *Container
	for index := range containers {
		if containers[index].ID == selectedID {
			selectedContainer = &containers[index]
			break
		}
	}

	if logVersion != m.containerLogEditorVersion {
		m.mu.RLock()
		lines := append([]string(nil), m.containerLogLines.Visible()...)
		m.mu.RUnlock()
		updateLogEditor(&m.containerLogEditor, &m.containerLogEditorSource, lines, logRunning && m.containerLogFollow.Value)
		m.containerLogEditorVersion = logVersion
	}
	m.handleContainerCopyShortcut(gtx)

	if m.containerLogLoadClick.Clicked(gtx) && selectedID != "" {
		m.loadContainerLogs(selectedID, selectedName, logTail, m.containerLogFollow.Value)
	}
	if m.containerLogStopClick.Clicked(gtx) {
		m.stopContainerLogs()
	}
	if m.containerLogSelectAllClick.Clicked(gtx) {
		m.selectAllContainerLog()
	}
	if m.containerLogCopyClick.Clicked(gtx) {
		m.copyContainerLog(gtx)
	}
	if m.containerLogExportClick.Clicked(gtx) && selectedID != "" {
		m.exportContainerLog(selectedID, selectedName, logTail)
	}
	if m.containerCopyClick.Clicked(gtx) {
		var text, label string
		switch subtab {
		case 1:
			text, label = composeProjectsText(compose), "Compose"
		case 2:
			text, label = swarmText(swarmServices, swarmNodes, swarmStacks), "Swarm"
		default:
			text, label = containersTextReport(runtime, containers, selectedID, details), "контейнеры"
		}
		m.copyContainerText(gtx, text, label)
	}
	if m.containerDetailCopyClick.Clicked(gtx) && selectedContainer != nil {
		m.copyContainerText(gtx, containerDetailsText(*selectedContainer, details), "контейнер "+selectedContainer.Name)
	}
	if m.composeCopyClick.Clicked(gtx) {
		m.copyContainerText(gtx, composeProjectsText(compose), "Compose")
	}
	if m.swarmCopyClick.Clicked(gtx) {
		m.copyContainerText(gtx, swarmText(swarmServices, swarmNodes, swarmStacks), "Swarm")
	}
	m.mu.RLock()
	logStatus = m.containerLogStatus
	logActionStatus = m.containerLogActionStatus
	copyStatus = m.containerCopyStatus
	m.mu.RUnlock()

	header := func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					status := runtime.summary()
					statusColor := colorFg
					if errText := errorText; errText != "" {
						status = errText
						statusColor = colorCrit
					} else if loading {
						status = "Опрос контейнеров…"
						statusColor = colorMuted
					} else if runtime.available() {
						statusColor = colorMuted
						if lastUpdate.IsZero() {
							status += " · ожидание данных"
						} else {
							status += fmt.Sprintf(" · обновлено %s", lastUpdate.Format("15:04:05"))
						}
					}
					children := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Контейнеры", 16, colorFg)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 12, status)
							label.Color = statusColor
							label.MaxLines = 2
							return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
						}),
					}
					if loaded && runtime.available() {
						running := 0
						for _, container := range containers {
							if container.State == "running" {
								running++
							}
						}
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, fmt.Sprintf("Всего: %d · running: %d", len(containers), running), 11, colorMuted)
							})
						}))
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
						return m.compactButton(gtx, &m.containerCopyClick, "Копировать", false)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.compactButton(gtx, &m.containerRefreshClick, "Обновить", false)
					})
				}),
			)
		})
	}

	subtabs := []string{"Контейнеры", "Compose", "Swarm"}
	subtabsRow := func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(subtabs))
		for index, title := range subtabs {
			index := index
			title := title
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.optionButton(gtx, &m.containerSubtabClicks[index], title, subtab == index)
			}))
		}
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
	}

	body := func(gtx layout.Context) layout.Dimensions {
		switch subtab {
		case 1:
			return m.layoutComposeProjects(gtx, compose)
		case 2:
			return m.layoutSwarm(gtx, runtime, swarmServices, swarmNodes, swarmStacks)
		default:
			return m.layoutContainersListAndDetail(gtx, containers, selectedID, selectedName, details, history,
				logCount, logRunning, logStatus, logActionStatus, logTail)
		}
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

var containerSubtabs = 3

func (m *monitorApp) layoutContainersListAndDetail(gtx layout.Context, containers []Container, selectedID, selectedName string, details ContainerDetails, history []ContainerSample, logCount int, logRunning bool, logStatus, logActionStatus string, logTail int) layout.Dimensions {
	if len(m.containerClicks) < len(containers) {
		m.containerClicks = make([]widget.Clickable, len(containers))
	}
	var selected *Container
	for index := range containers {
		if containers[index].ID == selectedID {
			selected = &containers[index]
			break
		}
	}

	filter := strings.ToLower(strings.TrimSpace(m.containerFilter.Text()))
	filtered := make([]Container, 0, len(containers))
	originalIndex := make([]int, 0, len(containers))
	for index, container := range containers {
		if filter != "" {
			haystack := strings.ToLower(container.Name + " " + container.Image + " " + container.State + " " + container.ComposeProject + " " + container.ComposeService + " " + container.SwarmService)
			if !strings.Contains(haystack, filter) {
				continue
			}
		}
		filtered = append(filtered, container)
		originalIndex = append(originalIndex, index)
	}

	left := func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.editor(gtx, &m.containerFilter, "Поиск контейнеров…")
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if len(containers) == 0 {
						return m.label(gtx, "Контейнеры не найдены", 13, colorMuted)
					}
					if len(filtered) == 0 {
						return m.label(gtx, "Ничего не найдено", 13, colorMuted)
					}
					return m.containerList.Layout(gtx, len(filtered), func(gtx layout.Context, item int) layout.Dimensions {
						container := filtered[item]
						index := originalIndex[item]
						active := container.ID == selectedID
						click := &m.containerClicks[index]
						if click.Clicked(gtx) && container.ID != selectedID {
							m.selectContainer(container.ID, container.Name)
						}
						stateColor := colorMuted
						switch container.State {
						case "running":
							stateColor = colorGood
						case "restarting", "paused", "created":
							stateColor = colorWarn
						case "exited", "dead":
							stateColor = colorMuted
						}
						if container.Health == "unhealthy" {
							stateColor = colorCrit
						}
						return layout.Inset{Bottom: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return material.Clickable(gtx, click, func(gtx layout.Context) layout.Dimensions {
								return layout.Stack{}.Layout(gtx,
									layout.Expanded(func(gtx layout.Context) layout.Dimensions {
										col := colorCard
										borderCol := colorBorder
										if active {
											col = colorInput
											borderCol = colorAccent
										}
										rect := image.Rectangle{Max: gtx.Constraints.Min}
										radius := gtx.Dp(unit.Dp(7))
										rr := clip.UniformRRect(rect, radius)
										paint.FillShape(gtx.Ops, col, rr.Op(gtx.Ops))
										borderW := float32(gtx.Dp(unit.Dp(1)))
										if borderW < 1 {
											borderW = 1
										}
										paint.FillShape(gtx.Ops, borderCol, clip.Stroke{Path: rr.Path(gtx.Ops), Width: borderW}.Op())
										return layout.Dimensions{Size: gtx.Constraints.Min}
									}),
									layout.Stacked(func(gtx layout.Context) layout.Dimensions {
										if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < 1<<30 {
											gtx.Constraints.Min.X = gtx.Constraints.Max.X
										}
										return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(9), Right: unit.Dp(9)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											children := []layout.FlexChild{
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
														layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
															label := material.Label(m.theme, 16, container.Name)
															label.Color = colorFg
															label.MaxLines = 1
															return label.Layout(gtx)
														}),
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															label := material.Label(m.theme, 12, container.State)
															label.Color = stateColor
															label.MaxLines = 1
															return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, label.Layout)
														}),
													)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													restarts := "—"
													if container.HasInspect {
														restarts = formatCount(container.RestartCount)
													}
													label := material.Label(m.theme, 12, "аптайм: "+containerUptimeText(container, ContainerDetails{})+" · перезапусков: "+restarts)
													label.Color = colorMuted
													label.MaxLines = 1
													return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													label := material.Label(m.theme, 11, container.Image)
													label.Color = colorMuted
													label.MaxLines = 1
													return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													text := container.State
													if container.ComposeProject != "" {
														text = "compose: " + container.ComposeProject
														if container.ComposeService != "" {
															text += "/" + container.ComposeService
														}
													} else if container.SwarmService != "" {
														text = "swarm: " + container.SwarmService
													}
													if container.HasStats {
														text += fmt.Sprintf(" · CPU %s · MEM %s", formatPercent(container.CPU), formatBytes(container.MemBytes))
													}
													label := material.Label(m.theme, 11, text)
													label.Color = colorMuted
													label.MaxLines = 1
													return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
												}),
											}
											return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
										})
									}),
								)
							})
						})
					})
				}),
			)
		})
	}

	right := func(gtx layout.Context) layout.Dimensions {
		if selected == nil {
			return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Выберите контейнер слева, чтобы увидеть статистику и логи", 13, colorMuted)
				})
			})
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.containerDetailCard(gtx, *selected, history, details)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.containerLogsCard(gtx, *selected, logCount, logRunning, logStatus, logActionStatus, logTail)
			}),
		)
	}

	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(0.36, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, left)
		}),
		layout.Flexed(0.64, right),
	)
}

func (m *monitorApp) containerDetailCard(gtx layout.Context, container Container, history []ContainerSample, details ContainerDetails) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		stateColor := colorMuted
		if container.State == "running" {
			stateColor = colorGood
		}
		if container.Health == "unhealthy" {
			stateColor = colorCrit
		}
		uptime := containerUptimeText(container, details)
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								label := material.Label(m.theme, 14, container.Name)
								label.Color = colorFg
								label.MaxLines = 1
								return label.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								label := material.Label(m.theme, 13, "аптайм "+uptime)
								label.Color = colorMuted
								label.MaxLines = 1
								return label.Layout(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return m.compactButton(gtx, &m.containerDetailCopyClick, "Копировать", false)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := material.Label(m.theme, 13, container.State)
						label.Color = stateColor
						label.MaxLines = 1
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, label.Layout)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				line := container.Image
				if container.Ports != "" {
					line += " · " + container.Ports
				}
				label := material.Label(m.theme, 12, line)
				label.Color = colorMuted
				label.MaxLines = 1
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
			}),
		}
		metaParts := make([]string, 0, 6)
		if details.ID != "" {
			if started, ok := parseContainerTime(details.StartedAt); ok {
				if details.RestartCount > 0 {
					metaParts = append(metaParts, "последний перезапуск: "+formatContainerTime(started))
				} else {
					metaParts = append(metaParts, "последний запуск: "+formatContainerTime(started))
				}
			}
			if details.RestartCount > 0 || details.RestartPolicy != "" {
				text := "перезапусков: " + formatCount(details.RestartCount)
				if details.RestartPolicy != "" {
					text += " (" + details.RestartPolicy + ")"
				}
				metaParts = append(metaParts, text)
			}
			if finished, ok := parseContainerTime(details.FinishedAt); ok {
				metaParts = append(metaParts, "остановлен: "+formatContainerTime(finished))
			}
		} else {
			if container.RunningFor != "" {
				metaParts = append(metaParts, container.RunningFor)
			}
			if container.ComposeProject != "" {
				metaParts = append(metaParts, "compose: "+container.ComposeProject+"/"+container.ComposeService)
			}
			if container.SwarmService != "" {
				metaParts = append(metaParts, "swarm: "+container.SwarmService+"/"+container.SwarmTask)
			}
		}
		if len(metaParts) > 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 12, strings.Join(metaParts, " · "))
				label.Color = colorMuted
				label.MaxLines = 2
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
			}))
		}
		extraParts := make([]string, 0, 5)
		if details.ID != "" {
			if created, ok := parseContainerTime(details.Created); ok {
				extraParts = append(extraParts, "создан: "+formatContainerTime(created))
			}
			if details.Running && details.PID > 0 {
				extraParts = append(extraParts, "PID: "+formatCount(details.PID))
			}
			if !details.Running && (details.Status != "" || details.ExitCode != 0 || details.OOMKilled) {
				extraParts = append(extraParts, fmt.Sprintf("код выхода: %s", formatCount(details.ExitCode)))
				if details.OOMKilled {
					extraParts = append(extraParts, "OOMKilled")
				}
			}
			if len(details.Networks) > 0 {
				extraParts = append(extraParts, "сети: "+strings.Join(details.Networks, ", "))
			}
			if details.Mounts > 0 {
				extraParts = append(extraParts, fmt.Sprintf("монтирований: %d", details.Mounts))
			}
		}
		if container.ComposeProject != "" && details.ID != "" {
			extraParts = append(extraParts, "compose: "+container.ComposeProject+"/"+container.ComposeService)
		}
		if container.SwarmService != "" && details.ID != "" {
			extraParts = append(extraParts, "swarm: "+container.SwarmService+"/"+container.SwarmTask)
		}
		if len(extraParts) > 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 12, strings.Join(extraParts, " · "))
				label.Color = colorMuted
				label.MaxLines = 2
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
			}))
		}
		valueOrDash := func(value string) string {
			if strings.TrimSpace(value) == "" {
				return "—"
			}
			return value
		}
		lastStart := valueOrDash(container.RunningFor)
		if started, ok := parseContainerTime(details.StartedAt); ok {
			lastStart = started.Local().Format("02.01 15:04:05")
		}
		tiles := [][2]string{}
		if container.HasStats {
			tiles = append(tiles,
				[2]string{"CPU", formatPercent(container.CPU)},
				[2]string{"Память", fmt.Sprintf("%s / %s (%s)", formatBytes(container.MemBytes), formatBytes(container.MemLimit), formatPercent(container.MemPercent))},
				[2]string{"PIDs", formatCount(container.PIDs)},
				[2]string{"Сеть", fmt.Sprintf("↓ %s · ↑ %s", formatRate(container.NetRxPerSec), formatRate(container.NetTxPerSec))},
				[2]string{"Блок I/O", fmt.Sprintf("чт. %s · зап. %s", formatRate(container.BlockReadPerSec), formatRate(container.BlockWritePerSec))},
				[2]string{"Последний запуск", lastStart},
			)
		} else {
			tiles = append(tiles, [2]string{"CPU", "—"}, [2]string{"Память", "—"}, [2]string{"PIDs", "—"},
				[2]string{"Сеть", "—"}, [2]string{"Блок I/O", "—"}, [2]string{"Последний запуск", lastStart})
		}
		for start := 0; start < len(tiles); start += 3 {
			start := start
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cells := make([]layout.FlexChild, 0, 3)
					for col := 0; col < 3; col++ {
						index := start + col
						if index >= len(tiles) {
							cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }))
							continue
						}
						tile := tiles[index]
						cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return m.label(gtx, tile[0], 10, colorMuted)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									label := material.Label(m.theme, 13, tile[1])
									label.Color = colorFg
									label.MaxLines = 2
									return label.Layout(gtx)
								}),
							)
						}))
					}
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(10))}.Layout(gtx, cells...)
				})
			}))
		}
		chartHeight := gtx.Dp(unit.Dp(126))
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = chartHeight
				gtx.Constraints.Max.Y = chartHeight
				return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(10))}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.containerMiniChart(gtx, "CPU", "%", colorAccent, func(sample ContainerSample) float64 { return sample.CPU }, history)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.containerMiniChart(gtx, "Память", "%", colorGood, func(sample ContainerSample) float64 { return sample.MemPercent }, history)
					}),
				)
			})
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) containerMiniChart(gtx layout.Context, title, valueUnit string, col color.NRGBA, value func(ContainerSample) float64, history []ContainerSample) layout.Dimensions {
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, colorBg, clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(unit.Dp(5))).Op(gtx.Ops))
	if size.X < 80 || size.Y < 60 {
		return layout.Dimensions{Size: size}
	}
	left, right, top, bottom := float32(gtx.Dp(unit.Dp(34))), float32(gtx.Dp(unit.Dp(6))), float32(gtx.Dp(unit.Dp(20))), float32(gtx.Dp(unit.Dp(16)))
	plotW, plotH := float32(size.X)-left-right, float32(size.Y)-top-bottom
	if plotW <= 2 || plotH <= 2 {
		return layout.Dimensions{Size: size}
	}
	current := 0.0
	if len(history) > 0 {
		current = value(history[len(history)-1])
	}
	m.drawTextInRect(gtx, title, image.Rect(4, 0, size.X/2, gtx.Dp(unit.Dp(20))), 11, colorMuted, text.Start)
	m.drawTextInRect(gtx, fmt.Sprintf("%.1f%s", current, valueUnit), image.Rect(size.X/2, 0, size.X-4, gtx.Dp(unit.Dp(20))), 11, col, text.End)
	if len(history) == 0 {
		m.drawTextInRect(gtx, "нет истории", image.Rect(int(left), int(top), int(size.X)-int(right), int(size.Y)), 11, colorMuted, text.Middle)
		return layout.Dimensions{Size: size}
	}
	// horizontal grid 0/50/100
	gridColor := colorGrid
	thickness := gtx.Dp(unit.Dp(1))
	if thickness < 1 {
		thickness = 1
	}
	for i := 0; i <= 2; i++ {
		y := int(top + plotH*float32(i)/2)
		paint.FillShape(gtx.Ops, gridColor, clip.Rect{Min: image.Pt(int(left), y), Max: image.Pt(int(size.X)-int(right), y+thickness)}.Op())
	}
	for i, label := range []string{"100", "50", "0"} {
		y := int(top+plotH*float32(i)/2) - gtx.Dp(unit.Dp(6))
		m.drawTextInRect(gtx, label, image.Rect(0, y, int(left)-4, y+gtx.Dp(unit.Dp(16))), 10, colorMuted, text.End)
	}
	startTs := history[0].Timestamp
	endTs := history[len(history)-1].Timestamp
	if endTs <= startTs {
		endTs = startTs + 1
	}
	xAt := func(ts int64) float32 {
		if ts < startTs {
			ts = startTs
		}
		if ts > endTs {
			ts = endTs
		}
		return left + float32(float64(ts-startTs)/float64(endTs-startTs))*plotW
	}
	yAt := func(v float64) float32 {
		if v < 0 {
			v = 0
		}
		if v > 100 {
			v = 100
		}
		return top + plotH - float32(v/100)*plotH
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	for index, sample := range history {
		point := f32.Pt(xAt(sample.Timestamp), yAt(value(sample)))
		if index == 0 {
			path.MoveTo(point)
		} else {
			path.LineTo(point)
		}
	}
	pathSpec := path.End()
	width := float32(gtx.Dp(unit.Dp(2)))
	if width < 1.5 {
		width = 1.5
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: pathSpec, Width: width}.Op())
	last := history[len(history)-1]
	dot := gtx.Dp(unit.Dp(4))
	if dot < 3 {
		dot = 3
	}
	cx, cy := int(xAt(last.Timestamp))-dot/2, int(yAt(value(last)))-dot/2
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(cx, cy, cx+dot, cy+dot), dot/2).Op(gtx.Ops))
	return layout.Dimensions{Size: size}
}

func (m *monitorApp) containerLogsCard(gtx layout.Context, container Container, logCount int, logRunning bool, logStatus, actionStatus string, logTail int) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 14, "Логи · "+container.Name)
				label.Color = colorFg
				label.MaxLines = 1
				return label.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(containerTailOptions)+2)
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Строк:", 11, colorMuted)
				}))
				for index, option := range containerTailOptions {
					index := index
					option := option
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.optionButton(gtx, &m.containerLogTailClicks[index], fmt.Sprintf("%d", option), logTail == option)
					}))
				}
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					m.containerLogFollow.Update(gtx)
					return layout.Inset{Left: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return material.CheckBox(m.theme, &m.containerLogFollow, "Следить").Layout(gtx)
					})
				}))
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					children := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.compactButton(gtx, &m.containerLogLoadClick, "Обновить", false)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.compactButton(gtx, &m.containerLogStopClick, "Стоп", false)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.compactButton(gtx, &m.containerLogSelectAllClick, "Выделить всё", false)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.compactButton(gtx, &m.containerLogCopyClick, "Копировать", false)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.compactButton(gtx, &m.containerLogExportClick, "Выгрузить", false)
							})
						}),
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				text := logStatus
				if actionStatus != "" {
					text = actionStatus
				}
				if text == "" {
					if logRunning {
						text = "Поток активен"
					} else {
						text = "Выделение — мышью, прокрутка — колесом"
					}
				}
				label := material.Label(m.theme, 11, text)
				label.Color = colorMuted
				label.MaxLines = 1
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(3)}.Layout(gtx, label.Layout)
			}),
		}
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					rect := image.Rectangle{Max: gtx.Constraints.Max}
					paintFill(gtx, colorBg, rect)
					return layout.Dimensions{Size: gtx.Constraints.Max}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					if logCount == 0 {
						return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Логи не загружены — нажмите «Обновить»", 11, colorMuted)
						})
					}
					return layout.UniformInset(unit.Dp(5)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = gtx.Constraints.Max
						style := material.Editor(m.theme, &m.containerLogEditor, "")
						style.Color = colorFg
						style.TextSize = 13
						style.SelectionColor = colorSelection
						return style.Layout(gtx)
					})
				}),
			)
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) layoutComposeProjects(gtx layout.Context, projects []ComposeProject) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, fmt.Sprintf("Docker Compose · проектов: %d", len(projects)), 15, colorFg)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.compactButton(gtx, &m.composeCopyClick, "Копировать", false)
					}),
				)
			}),
		}
		if len(projects) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Compose не найден или проектов нет", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		headers := []string{"Проект", "Статус", "Сервисы", "Контейнеры", "Config files"}
		weights := []float32{1.4, 1.1, 2.6, 0.9, 2.0}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.containerTableRow(gtx, headers, weights, true, false)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.composeList.Layout(gtx, len(projects), func(gtx layout.Context, index int) layout.Dimensions {
					project := projects[index]
					services := make([]string, 0, len(project.Services))
					for _, service := range project.Services {
						services = append(services, fmt.Sprintf("%s (%d/%d)", service.Name, service.Running, service.Total))
					}
					cells := []string{
						project.Name,
						project.Status,
						strings.Join(services, ", "),
						fmt.Sprintf("%d/%d", project.Running, project.Total),
						project.ConfigFiles,
					}
					return m.containerTableRow(gtx, cells, weights, false, index%2 == 1)
				})
			}),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) layoutSwarm(gtx layout.Context, runtime ContainerRuntime, services []SwarmService, nodes []SwarmNode, stacks []SwarmStack) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		if runtime.Kind != "docker" {
			if runtime.Kind == "podman" {
				return m.label(gtx, "Podman не поддерживает Docker Swarm", 13, colorMuted)
			}
			return m.label(gtx, "Docker/Podman не найдены", 13, colorMuted)
		}
		if runtime.SwarmState != "active" {
			return m.label(gtx, "Docker Swarm не активен на этом сервере", 13, colorMuted)
		}
		if !runtime.SwarmManager {
			return m.label(gtx, "Swarm активен, но этот узел не является manager — список сервисов и узлов недоступен", 13, colorMuted)
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Docker Swarm", 16, colorFg)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.compactButton(gtx, &m.swarmCopyClick, "Копировать", false)
					}),
				)
			}),
		}
		rows := make([]layout.Widget, 0, 8+len(services)+len(nodes)+len(stacks))
		sectionTitle := func(text string) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(12), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, text, 15, colorFg)
				})
			}
		}
		emptyLine := func(text string) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, text, 13, colorMuted)
				})
			}
		}
		headerRow := func(headers []string, weights []float32) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return m.containerTableRow(gtx, headers, weights, true, false)
			}
		}
		dataRow := func(cells []string, weights []float32, striped bool) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return m.containerTableRow(gtx, cells, weights, false, striped)
			}
		}

		rows = append(rows, sectionTitle(fmt.Sprintf("Сервисы Swarm · %d", len(services))))
		rows = append(rows, headerRow([]string{"Сервис", "Режим", "Реплики", "Образ", "Порты"}, []float32{1.7, 1.0, 0.8, 2.2, 1.4}))
		if len(services) == 0 {
			rows = append(rows, emptyLine("Сервисов нет"))
		} else {
			for index, service := range services {
				service := service
				rows = append(rows, dataRow([]string{service.Name, service.Mode, service.Replicas, service.Image, service.Ports}, []float32{1.7, 1.0, 0.8, 2.2, 1.4}, index%2 == 1))
			}
		}

		rows = append(rows, sectionTitle(fmt.Sprintf("Узлы Swarm · %d", len(nodes))))
		rows = append(rows, headerRow([]string{"Узел", "Статус", "Доступность", "Manager", "Engine"}, []float32{1.5, 0.9, 1.1, 1.4, 1.0}))
		if len(nodes) == 0 {
			rows = append(rows, emptyLine("Узлы не получены"))
		} else {
			for index, node := range nodes {
				rows = append(rows, dataRow([]string{node.Hostname, node.Status, node.Availability, node.ManagerStatus, node.EngineVersion}, []float32{1.5, 0.9, 1.1, 1.4, 1.0}, index%2 == 1))
			}
		}

		rows = append(rows, sectionTitle(fmt.Sprintf("Стеки · %d", len(stacks))))
		rows = append(rows, headerRow([]string{"Стек", "Сервисы", "Orchestrator"}, []float32{1.6, 1.0, 1.6}))
		if len(stacks) == 0 {
			rows = append(rows, emptyLine("Стеков нет"))
		} else {
			for index, stack := range stacks {
				rows = append(rows, dataRow([]string{stack.Name, stack.Services, stack.Orchestrator}, []float32{1.6, 1.0, 1.6}, index%2 == 1))
			}
		}

		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return m.swarmList.Layout(gtx, len(rows), func(gtx layout.Context, index int) layout.Dimensions {
				return rows[index](gtx)
			})
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
