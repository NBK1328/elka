package monitoring

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	xssh "golang.org/x/crypto/ssh"

	"elka-desktop/backend/internal/services/ssh"
)

const (
	tabOverview = iota
	tabDetails
	tabServices
	tabTools
	tabThresholds
	tabContainers
	tabSystem
)

var tabTitles = []string{"Обзор", "Детали", "Сервисы и логи", "Инструменты", "Пороги", "Контейнеры", "Система"}

var serviceLineOptions = []int{100, 300, 1000, 5000, 10000}
var serviceFormatOptions = []string{"short-iso", "short", "cat", "json"}
var sampleIntervalOptions = []int{1, 2, 5, 10, 30, 60}

type logBuffer struct {
	lines   []string
	limit   int
	version uint64
}

func normalizeLogLine(line string) string {
	line = strings.TrimSuffix(line, "\r")
	return strings.ReplaceAll(line, "\t", "    ")
}

func (b *logBuffer) Append(line string) {
	if b.limit <= 0 {
		b.limit = LogBufferLimit
	}
	b.lines = append(b.lines, normalizeLogLine(line))
	// Keep a small slack instead of letting the buffer grow to twice the limit. Trimming in place
	// reuses the backing array and keeps log memory bounded even while a stream writes quickly.
	slack := b.limit / 8
	if slack < 1 {
		slack = 1
	}
	if len(b.lines) > b.limit+slack {
		copy(b.lines, b.lines[len(b.lines)-b.limit:])
		b.lines = b.lines[:b.limit]
		backing := b.lines[:cap(b.lines)]
		for index := b.limit; index < len(backing); index++ {
			backing[index] = ""
		}
	}
	b.version++
}

func (b *logBuffer) SetLines(lines []string) {
	if len(lines) > b.limit && b.limit > 0 {
		lines = lines[len(lines)-b.limit:]
	}
	b.lines = b.lines[:0]
	for _, line := range lines {
		b.lines = append(b.lines, normalizeLogLine(line))
	}
	b.version++
}

func (b *logBuffer) Len() int { return len(b.lines) }

func (b *logBuffer) Visible() []string {
	if b.limit > 0 && len(b.lines) > b.limit {
		return b.lines[len(b.lines)-b.limit:]
	}
	return b.lines
}

func (b *logBuffer) Tail(limit int) []string {
	visible := b.Visible()
	if len(visible) > limit {
		visible = visible[len(visible)-limit:]
	}
	out := make([]string, len(visible))
	copy(out, visible)
	return out
}

type monitorApp struct {
	cfg    WindowConfig
	ctx    context.Context
	cancel context.CancelFunc
	window *app.Window
	theme  *material.Theme

	mu         sync.RWMutex
	thresholds Thresholds

	activeTab int
	tabClicks [7]widget.Clickable

	// Connection and sampling state.
	status       string
	connected    bool
	current      Sample
	hasCurrent   bool
	history      []Sample
	lastError    string
	samplingDone chan struct{}

	cmdMu     sync.Mutex
	cmdClient *xssh.Client
	cmdJumps  []*xssh.Client

	// Snapshot.
	snapshotClick                    widget.Clickable
	snapshotStatus                   string
	snapshotStatusToken              int
	snapshotDialogOpen               bool
	snapshotUseSelectedRange         bool
	snapshotIncludeProcesses         widget.Bool
	snapshotIncludeCoreProcesses     widget.Bool
	snapshotIncludeUsers             widget.Bool
	snapshotDialogRangeAllClick      widget.Clickable
	snapshotDialogRangeSelectedClick widget.Clickable
	snapshotDialogCancelClick        widget.Clickable
	snapshotDialogSaveClick          widget.Clickable
	themeName                        string
	themeToggleClick                 widget.Clickable

	// Throttles UI invalidation while a log/tool stream is producing many lines.
	invalidMu      sync.Mutex
	lastInvalidate time.Time

	// Services page.
	servicesLoading          bool
	servicesLoaded           bool
	servicesError            string
	services                 []ServiceUnit
	serviceClicks            []widget.Clickable
	serviceFilter            widget.Editor
	selectedService          string
	selectedServiceIndex     int
	serviceLines             int
	serviceFormat            string
	serviceFollow            widget.Bool
	serviceLogLines          logBuffer
	serviceLogList           layout.List
	serviceLogStatus         string
	serviceLogActionStatus   string
	serviceLogGeneration     int
	serviceLogCancel         context.CancelFunc
	serviceLogRunning        bool
	serviceLogExporting      bool
	serviceLogEditor         widget.Editor
	serviceLogEditorVersion  uint64
	serviceLogEditorSource   string
	serviceLinesClicks       [5]widget.Clickable
	serviceFormatClicks      [4]widget.Clickable
	serviceLoadClick         widget.Clickable
	serviceStopClick         widget.Clickable
	serviceLogCopyClick      widget.Clickable
	serviceLogSelectAllClick widget.Clickable
	serviceLogExportClick    widget.Clickable
	servicesRefreshClick     widget.Clickable

	// Tools page.
	toolTabs       int
	toolTabClicks  [3]widget.Clickable
	tcpdumpIface   widget.Editor
	tcpdumpFilter  widget.Editor
	tcpdumpPackets widget.Editor
	tcpdumpSudo    widget.Bool
	tailPath       widget.Editor
	tailFollow     widget.Bool
	grepPath       widget.Editor
	grepPattern    widget.Editor
	grepIgnoreCase widget.Bool
	grepFixed      widget.Bool
	toolLines      widget.Editor
	toolStartClick widget.Clickable
	toolStopClick  widget.Clickable
	toolRunning    bool
	toolCancel     context.CancelFunc
	toolOutput     logBuffer
	toolList       layout.List
	toolStatus     string
	toolKind       string

	// Details: processes of the selected CPU core, loaded only on click.
	coreClicks           []widget.Clickable
	coreProcessesCore    int
	coreProcessesName    string
	coreProcesses        []CoreProcess
	coreProcessesLoading bool
	coreProcessesError   string
	coreProcessesRefresh widget.Clickable
	coreProcessesClose   widget.Clickable

	// Containers page: Docker/Podman detection, containers, compose, swarm and logs.
	containersStarted          bool
	containerGeneration        int
	containerCancel            context.CancelFunc
	containersLoading          bool
	containersLoaded           bool
	containersError            string
	containerRuntime           ContainerRuntime
	containers                 []Container
	composeProjects            []ComposeProject
	swarmServices              []SwarmService
	swarmNodes                 []SwarmNode
	swarmStacks                []SwarmStack
	containerHistory           map[string][]ContainerSample
	containerPrevCounters      map[string]containerCounters
	containerLastUpdate        time.Time
	containerSubtabs           int
	containerSubtabClicks      [3]widget.Clickable
	containerRefreshClick      widget.Clickable
	containerFilter            widget.Editor
	containerList              layout.List
	composeList                layout.List
	swarmList                  layout.List
	containerClicks            []widget.Clickable
	selectedContainerID        string
	selectedContainerName      string
	selectedContainerDetails   ContainerDetails
	containerKick              chan struct{}
	containerCopyClick         widget.Clickable
	containerDetailCopyClick   widget.Clickable
	composeCopyClick           widget.Clickable
	swarmCopyClick             widget.Clickable
	containerCopyStatus        string
	containerLogLines          logBuffer
	containerLogEditor         widget.Editor
	containerLogEditorVersion  uint64
	containerLogEditorSource   string
	containerLogStatus         string
	containerLogActionStatus   string
	containerLogCancel         context.CancelFunc
	containerLogRunning        bool
	containerLogExporting      bool
	containerLogGeneration     int
	containerLogTail           int
	containerLogFollow         widget.Bool
	containerLogTailClicks     [5]widget.Clickable
	containerLogLoadClick      widget.Clickable
	containerLogStopClick      widget.Clickable
	containerLogCopyClick      widget.Clickable
	containerLogSelectAllClick widget.Clickable
	containerLogExportClick    widget.Clickable

	// System page: processes, listening ports, cron and systemd timers.
	systemSubtabs              int
	systemSubtabClicks         [3]widget.Clickable
	systemRefreshClick         widget.Clickable
	systemCopyClick            widget.Clickable
	systemCopyStatus           string
	systemProcesses            []SystemProcess
	systemProcessesLoading     bool
	systemProcessesLoaded      bool
	systemProcessesError       string
	systemProcessesGeneration  int
	systemPorts                []SystemPort
	systemPortsLoading         bool
	systemPortsLoaded          bool
	systemPortsError           string
	systemPortsGeneration      int
	systemTimers               []SystemTimer
	systemTimersLoading        bool
	systemTimersLoaded         bool
	systemTimersError          string
	systemTimersGeneration     int
	systemProcessesUpdated     time.Time
	systemPortsUpdated         time.Time
	systemTimersUpdated        time.Time
	systemProcessFilter        widget.Editor
	systemPortFilter           widget.Editor
	systemTimerFilter          widget.Editor
	systemProcessList          layout.List
	systemPortList             layout.List
	systemTimerList            layout.List
	systemProcessSort          int
	systemProcessSortDesc      bool
	systemProcessHeaderClicks  [8]widget.Clickable
	systemPortSort             int
	systemPortSortDesc         bool
	systemPortHeaderClicks     [6]widget.Clickable
	systemTimerSort            int
	systemTimerSortDesc        bool
	systemTimerHeaderClicks    [6]widget.Clickable
	systemRowClicks            []widget.Clickable
	systemDetailEditor         widget.Editor
	systemDetailSource         string
	systemDetailCopyClick      widget.Clickable
	systemDetailSelectAllClick widget.Clickable
	systemSelectedProcessPID   int
	systemSelectedPortKey      string
	systemSelectedTimerKey     string

	// Overview time range and sampling frequency.
	pauseClick           widget.Clickable
	metricsPaused        bool
	pausedWindowEndMs    int64
	collectorWake        chan struct{}
	chartMinutes         float64
	chartResetClick      widget.Clickable
	rangePresetClicks    [8]widget.Clickable
	rangeDropdown        chartDropdownState
	intervalDropdown     chartDropdownState
	chart                chartInteraction
	sampleInterval       int
	sampleIntervalClicks [6]widget.Clickable
	collectorCancel      context.CancelFunc
	collectorGeneration  int

	// Thresholds page.
	thresholdEditors map[string]*widget.Editor
	thresholdApply   widget.Clickable
	thresholdStatus  string

	// Lists.
	overviewList   layout.List
	detailsList    layout.List
	toolsList      layout.List
	thresholdsList layout.List
	servicesList   layout.List
}

func RunFromStdin() error {
	cfg, err := ReadWindowConfig(os.Stdin)
	if !cfg.DebugLog {
		log.SetOutput(io.Discard)
	} else {
		log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	}
	if err != nil {
		log.Printf("monitor helper: read configuration: %v", err)
		return fmt.Errorf("read monitoring configuration: %w", err)
	}
	log.Printf("monitor helper: starting window for %s (%s)", cfg.Host, cfg.Title)
	parentClosed := make(chan struct{})
	go func() {
		var buf [256]byte
		for {
			if _, err := os.Stdin.Read(buf[:]); err != nil {
				close(parentClosed)
				return
			}
		}
	}()
	return runWithParent(cfg, parentClosed)
}

func Run(cfg WindowConfig) error {
	return runWithParent(cfg, nil)
}

func runWithParent(cfg WindowConfig, parentClosed <-chan struct{}) error {
	// A monitoring helper is a short-lived single-window process. Keep Go's heap headroom tight
	// (the history buffer and chart redraws are the only significant live allocations) and cap
	// the heap so transient snapshot/UI allocations are collected and returned earlier.
	debug.SetGCPercent(60)
	debug.SetMemoryLimit(128 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	m := newMonitorApp(ctx, cancel, cfg)
	// Gio requires app.Main to own the main goroutine while the window event loop runs in
	// another goroutine. Without app.Main the macOS NSApplication never finishes launching and
	// the window stays invisible even though the process and its SSH connections are alive.
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("monitor window panic: %v\n%s", recovered, debug.Stack())
				cancel()
				m.shutdown()
				os.Exit(2)
			}
		}()
		err := m.runWindow()
		log.Printf("monitor window: event loop returned, err=%v", err)
		cancel()
		m.shutdown()
		os.Exit(0)
	}()
	if parentClosed != nil {
		go func() {
			<-parentClosed
			log.Printf("monitor helper: parent application closed, shutting down")
			cancel()
			m.shutdown()
			os.Exit(0)
		}()
	}
	app.Main()
	return nil
}

func newMonitorApp(ctx context.Context, cancel context.CancelFunc, cfg WindowConfig) *monitorApp {
	theme := material.NewTheme()
	theme.TextSize = 15
	m := &monitorApp{
		cfg:                   cfg,
		ctx:                   ctx,
		cancel:                cancel,
		theme:                 theme,
		thresholds:            loadThresholds(cfg.AppDir),
		chartMinutes:          5,
		sampleInterval:        1,
		collectorWake:         make(chan struct{}, 1),
		coreProcessesCore:     -1,
		status:                "Подключение…",
		serviceLines:          100,
		serviceFormat:         "short-iso",
		serviceLogLines:       logBuffer{limit: LogBufferLimit},
		serviceLogList:        layout.List{Axis: layout.Vertical, ScrollToEnd: true},
		serviceLogEditor:      newLogEditor(),
		containerRuntime:      ContainerRuntime{},
		containerKick:         make(chan struct{}, 1),
		containerHistory:      make(map[string][]ContainerSample),
		containerPrevCounters: make(map[string]containerCounters),
		containerLogLines:     logBuffer{limit: LogBufferLimit},
		containerLogEditor:    newLogEditor(),
		containerLogTail:      100,
		containerFilter:       widget.Editor{SingleLine: true},
		containerList:         layout.List{Axis: layout.Vertical},
		composeList:           layout.List{Axis: layout.Vertical},
		swarmList:             layout.List{Axis: layout.Vertical},
		systemProcessFilter:   widget.Editor{SingleLine: true},
		systemPortFilter:      widget.Editor{SingleLine: true},
		systemTimerFilter:     widget.Editor{SingleLine: true},
		systemProcessList:     layout.List{Axis: layout.Vertical},
		systemPortList:        layout.List{Axis: layout.Vertical},
		systemTimerList:       layout.List{Axis: layout.Vertical},
		systemProcessSort:     2,
		systemProcessSortDesc: true,
		systemPortSort:        2,
		systemTimerSort:       1,
		systemDetailEditor:    newLogEditor(),
		overviewList:          layout.List{Axis: layout.Vertical},
		detailsList:           layout.List{Axis: layout.Vertical},
		servicesList:          layout.List{Axis: layout.Vertical},
		toolsList:             layout.List{Axis: layout.Vertical},
		thresholdsList:        layout.List{Axis: layout.Vertical},
		toolOutput:            logBuffer{limit: LogBufferLimit},
		toolList:              layout.List{Axis: layout.Vertical, ScrollToEnd: true},
		thresholdEditors:      make(map[string]*widget.Editor),
	}
	for i := range serviceLineOptions {
		_ = i
	}
	for i := range serviceFormatOptions {
		_ = i
	}
	for _, key := range []string{"cpuWarn", "cpuCrit", "ioWaitWarn", "ioWaitCrit", "ramWarn", "ramCrit", "swapWarn", "swapCrit", "diskWarn", "diskCrit", "diskAwaitWarn", "diskAwaitCrit", "loadWarn", "loadCrit"} {
		editor := &widget.Editor{SingleLine: true}
		m.thresholdEditors[key] = editor
	}
	m.syncThresholdEditors()
	m.serviceFilter.SingleLine = true
	m.tcpdumpIface.SingleLine = true
	m.tcpdumpFilter.SingleLine = true
	m.tcpdumpPackets.SingleLine = true
	m.tailPath.SingleLine = true
	m.tailPath.SetText("/var/log/syslog")
	m.grepPath.SingleLine = true
	m.grepPattern.SingleLine = true
	m.rangeDropdown.editor.SingleLine = true
	m.intervalDropdown.editor.SingleLine = true
	m.toolLines.SingleLine = true
	m.grepPath.SetText("/var/log/syslog")
	m.tcpdumpPackets.SetText("100")
	m.toolLines.SetText("300")
	m.tailFollow.Value = true
	m.grepFixed.Value = true
	m.applyTheme(initialMonitorTheme(cfg.AppDir))
	return m
}

func (m *monitorApp) runWindow() error {
	window := &app.Window{}
	m.window = window
	window.Option(app.Title("Elka Monitoring — " + m.cfg.Title))
	window.Option(app.Size(unit.Dp(1280), unit.Dp(860)))
	window.Option(app.MinSize(unit.Dp(980), unit.Dp(640)))

	go m.startCollector()
	go m.loadServices()

	ops := new(op.Ops)
	for {
		switch e := window.Event().(type) {
		case app.DestroyEvent:
			log.Printf("monitor window: destroy event err=%v", e.Err)
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(ops, e)
			var layoutPanic any
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						layoutPanic = recovered
						m.resetLists()
						log.Printf("monitor layout panic: %v\n%s", recovered, debug.Stack())
					}
				}()
				m.layout(gtx)
			}()
			if layoutPanic == nil {
				e.Frame(ops)
				continue
			}
			// The failed frame may have left Gio's internal op stack unbalanced (Reset does not
			// clear its multi-op flag), so never reuse that buffer. Switch future frames to a fresh
			// buffer and render the fallback into another new one.
			ops = new(op.Ops)
			fresh := new(op.Ops)
			fallbackGtx := app.NewContext(fresh, e)
			func() {
				defer func() {
					if recovered := recover(); recovered != nil {
						log.Printf("monitor fallback layout panic: %v", recovered)
					}
				}()
				m.drawFatalError(fallbackGtx, fmt.Sprintf("Ошибка отрисовки мониторинга: %v", layoutPanic))
			}()
			e.Frame(fresh)
		}
	}
}

func (m *monitorApp) drawFatalError(gtx layout.Context, message string) {
	paint.FillShape(gtx.Ops, colorBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Мониторинг не смог отрисовать данные", 18, colorFg)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 14, message)
				label.Color = colorCrit
				label.MaxLines = 6
				return label.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Для подробностей включите диагностический лог мониторинга в настройках приложения.", 13, colorMuted)
			}),
		)
	})
}

func (m *monitorApp) shutdown() {
	m.cancel()
	m.mu.Lock()
	cancel := m.serviceLogCancel
	m.serviceLogCancel = nil
	m.serviceLogRunning = false
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.mu.Lock()
	toolCancel := m.toolCancel
	m.toolCancel = nil
	m.toolRunning = false
	m.mu.Unlock()
	if toolCancel != nil {
		toolCancel()
	}
	m.mu.Lock()
	containerCancel := m.containerCancel
	m.containerCancel = nil
	containerLogCancel := m.containerLogCancel
	m.containerLogCancel = nil
	m.containerLogRunning = false
	m.mu.Unlock()
	if containerCancel != nil {
		containerCancel()
	}
	if containerLogCancel != nil {
		containerLogCancel()
	}
	m.cmdMu.Lock()
	if m.cmdClient != nil {
		_ = m.cmdClient.Close()
		m.cmdClient = nil
	}
	for i := len(m.cmdJumps) - 1; i >= 0; i-- {
		_ = m.cmdJumps[i].Close()
	}
	m.cmdJumps = nil
	m.cmdMu.Unlock()
}

// resetLists discards the unfinished state a Gio layout.List keeps when a child panics. Without
// this the next frame fails with "unfinished child" forever.
func (m *monitorApp) resetLists() {
	m.overviewList = layout.List{Axis: layout.Vertical}
	m.detailsList = layout.List{Axis: layout.Vertical}
	m.servicesList = layout.List{Axis: layout.Vertical}
	m.toolsList = layout.List{Axis: layout.Vertical}
	m.thresholdsList = layout.List{Axis: layout.Vertical}
	m.serviceLogList = layout.List{Axis: layout.Vertical, ScrollToEnd: true}
	m.toolList = layout.List{Axis: layout.Vertical, ScrollToEnd: true}
	m.containerList = layout.List{Axis: layout.Vertical}
	m.composeList = layout.List{Axis: layout.Vertical}
	m.swarmList = layout.List{Axis: layout.Vertical}
	m.systemProcessList = layout.List{Axis: layout.Vertical}
	m.systemPortList = layout.List{Axis: layout.Vertical}
	m.systemTimerList = layout.List{Axis: layout.Vertical}
}

func (m *monitorApp) invalidate() {
	if m.window != nil {
		m.window.Invalidate()
	}
}

func (m *monitorApp) throttledInvalidate() {
	m.invalidMu.Lock()
	now := time.Now()
	if now.Sub(m.lastInvalidate) < 100*time.Millisecond {
		m.invalidMu.Unlock()
		return
	}
	m.lastInvalidate = now
	m.invalidMu.Unlock()
	m.invalidate()
}

func (m *monitorApp) sampleIntervalSeconds() int {
	m.mu.RLock()
	interval := m.sampleInterval
	m.mu.RUnlock()
	if interval < 1 {
		interval = 1
	}
	if interval > 3600 {
		interval = 3600
	}
	return interval
}

// setSampleInterval applies a new remote collector frequency immediately. The active collector
// stream is restarted so the next tick uses the selected sleep interval.
func (m *monitorApp) setSampleInterval(seconds int) {
	if seconds < 1 {
		seconds = 1
	}
	if seconds > 3600 {
		seconds = 3600
	}
	m.mu.Lock()
	if m.sampleInterval == seconds {
		m.mu.Unlock()
		return
	}
	m.sampleInterval = seconds
	cancel := m.collectorCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.invalidate()
}

func (m *monitorApp) isMetricsPaused() bool {
	m.mu.RLock()
	paused := m.metricsPaused
	m.mu.RUnlock()
	return paused
}

func (m *monitorApp) chartNowMs() int64 {
	if m.metricsPaused && m.pausedWindowEndMs > 0 {
		return m.pausedWindowEndMs
	}
	return time.Now().UnixMilli()
}

func (m *monitorApp) wakeCollector() {
	select {
	case m.collectorWake <- struct{}{}:
	default:
	}
}

func (m *monitorApp) setMetricsPaused(paused bool) {
	m.mu.Lock()
	if m.metricsPaused == paused {
		m.mu.Unlock()
		return
	}
	m.metricsPaused = paused
	cancel := m.collectorCancel
	if paused {
		m.pausedWindowEndMs = time.Now().UnixMilli()
		m.status = "Пауза"
	} else {
		m.pausedWindowEndMs = 0
		if m.connected {
			m.status = "Загрузка метрик…"
		} else {
			m.status = "Подключение…"
		}
	}
	m.mu.Unlock()
	if paused && cancel != nil {
		// Closing the current SSH session stops the remote loop; the SSH connection stays open.
		cancel()
	}
	if !paused {
		m.wakeCollector()
	}
	m.invalidate()
}

func (m *monitorApp) startCollector() {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("collector panic: %v\n%s", recovered, debug.Stack())
			m.mu.Lock()
			m.status = "Ошибка мониторинга"
			m.lastError = fmt.Sprintf("ошибка сбора метрик: %v", recovered)
			m.mu.Unlock()
			m.invalidate()
		}
	}()
	log.Printf("collector: connecting to %s:%s as %q (jumps: %d)", m.cfg.Connection.Host, fmt.Sprintf("%d", m.cfg.Connection.Port), m.cfg.Connection.Username, len(m.cfg.Connection.JumpHosts))
	var client *xssh.Client
	var jumps []*xssh.Client
	defer func() { closeCollectorConnection(client, jumps) }()
	for {
		if m.ctx.Err() != nil {
			return
		}
		if client == nil {
			var err error
			client, jumps, err = dialCollector(&m.cfg.Connection)
			if err != nil {
				log.Printf("collector: dial error: %v", err)
				m.mu.Lock()
				m.connected = false
				m.status = "Нет соединения"
				m.lastError = err.Error()
				m.mu.Unlock()
				m.invalidate()
				return
			}
		}
		if m.isMetricsPaused() {
			m.mu.Lock()
			if m.metricsPaused {
				m.status = "Пауза"
			}
			m.mu.Unlock()
			m.invalidate()
			select {
			case <-m.ctx.Done():
				return
			case <-m.collectorWake:
			}
			continue
		}

		interval := m.sampleIntervalSeconds()
		ctx, cancel := context.WithCancel(m.ctx)
		m.mu.Lock()
		m.collectorGeneration++
		generation := m.collectorGeneration
		m.collectorCancel = cancel
		paused := m.metricsPaused
		m.mu.Unlock()
		if paused {
			cancel()
			continue
		}
		log.Printf("collector: sampling interval %d s", interval)
		err := runCollectorSession(ctx, client, interval, func() {
			log.Printf("collector: SSH connected, waiting for first metrics sample")
			m.mu.Lock()
			if !m.metricsPaused {
				m.status = "Загрузка метрик…"
			}
			m.mu.Unlock()
			m.invalidate()
		}, func(sample Sample) {
			m.mu.Lock()
			if m.metricsPaused {
				m.mu.Unlock()
				return
			}
			m.current = sample
			m.hasCurrent = true
			// Only the latest sample needs per-core/interface/disk/user details for the UI and
			// snapshots. Historical points feed scalar charts, so dropping those slices from the
			// history avoids retaining thousands of copies of them for two hours.
			m.history = appendHistorySample(m.history, compactHistorySample(sample))
			m.connected = true
			m.status = "Подключено"
			m.lastError = ""
			m.mu.Unlock()
			m.invalidate()
		})
		intentional := ctx.Err() != nil
		cancel()
		m.mu.Lock()
		if m.collectorGeneration == generation {
			m.collectorCancel = nil
		}
		paused = m.metricsPaused
		m.mu.Unlock()
		if m.ctx.Err() != nil {
			return
		}
		if paused {
			continue
		}
		if intentional {
			m.mu.Lock()
			if !m.metricsPaused {
				m.status = "Переподключение…"
			}
			m.mu.Unlock()
			m.invalidate()
			continue
		}
		if err != nil {
			log.Printf("collector: stopped with error: %v", err)
			closeCollectorConnection(client, jumps)
			client, jumps = nil, nil
			m.mu.Lock()
			m.connected = false
			m.status = "Нет соединения"
			m.lastError = err.Error()
			m.mu.Unlock()
			m.invalidate()
			return
		}
	}
}

func (m *monitorApp) commandClient(ctx context.Context) (*xssh.Client, error) {
	m.cmdMu.Lock()
	defer m.cmdMu.Unlock()
	if m.cmdClient != nil {
		return m.cmdClient, nil
	}
	client, jumps, err := ssh.DialMonitorClient(&m.cfg.Connection)
	if err != nil {
		return nil, err
	}
	m.cmdClient = client
	m.cmdJumps = jumps
	go func() {
		<-ctx.Done()
		m.cmdMu.Lock()
		if m.cmdClient == client {
			_ = client.Close()
			m.cmdClient = nil
			for index := len(m.cmdJumps) - 1; index >= 0; index-- {
				_ = m.cmdJumps[index].Close()
			}
			m.cmdJumps = nil
		}
		m.cmdMu.Unlock()
	}()
	return client, nil
}

// resetCommandClient closes the shared command SSH client after a transport error so the next
// request reconnects instead of reusing a dead connection. Errors reported by the remote command
// itself (non-zero exit status) leave the connection intact.
func (m *monitorApp) resetCommandClient(client *xssh.Client, err error) bool {
	if client == nil || err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var exitErr *xssh.ExitError
	if errors.As(err, &exitErr) {
		return false
	}
	reset := false
	m.cmdMu.Lock()
	if m.cmdClient == client {
		_ = client.Close()
		m.cmdClient = nil
		for index := len(m.cmdJumps) - 1; index >= 0; index-- {
			_ = m.cmdJumps[index].Close()
		}
		m.cmdJumps = nil
		log.Printf("monitor: command SSH client reset after error: %v", err)
		reset = true
	}
	m.cmdMu.Unlock()
	return reset
}

func (m *monitorApp) closeCommandClient() {
	m.cmdMu.Lock()
	if m.cmdClient != nil {
		_ = m.cmdClient.Close()
		m.cmdClient = nil
	}
	for i := len(m.cmdJumps) - 1; i >= 0; i-- {
		_ = m.cmdJumps[i].Close()
	}
	m.cmdJumps = nil
	m.cmdMu.Unlock()
}

func (m *monitorApp) layout(gtx layout.Context) {
	paint.FillShape(gtx.Ops, colorBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
	height := gtx.Constraints.Max.Y
	crossMin, crossMax := gtx.Constraints.Min.X, gtx.Constraints.Max.X

	toolbarGtx := gtx
	toolbarGtx.Constraints = layout.Constraints{Min: image.Pt(crossMin, 0), Max: image.Pt(crossMax, height)}
	toolbarMacro := op.Record(gtx.Ops)
	toolbarDims := m.layoutToolbar(toolbarGtx)
	toolbarCall := toolbarMacro.Stop()

	remaining := height - toolbarDims.Size.Y
	if remaining < 0 {
		remaining = 0
	}
	tabsGtx := gtx
	tabsGtx.Constraints = layout.Constraints{Min: image.Pt(crossMin, 0), Max: image.Pt(crossMax, remaining)}
	tabsMacro := op.Record(gtx.Ops)
	tabsDims := m.layoutTabs(tabsGtx)
	tabsCall := tabsMacro.Stop()

	remaining -= tabsDims.Size.Y
	if remaining < 0 {
		remaining = 0
	}
	contentGtx := gtx
	contentGtx.Constraints = layout.Constraints{Min: image.Pt(crossMin, remaining), Max: image.Pt(crossMax, remaining)}
	contentMacro := op.Record(gtx.Ops)
	m.layoutContent(contentGtx)
	contentCall := contentMacro.Stop()

	// Paint content before the bars so dropdown menus opened from the top-right controls overlay
	// the dashboard instead of being hidden underneath it.
	contentOffset := op.Offset(image.Pt(0, toolbarDims.Size.Y+tabsDims.Size.Y)).Push(gtx.Ops)
	contentCall.Add(gtx.Ops)
	contentOffset.Pop()
	tabsOffset := op.Offset(image.Pt(0, toolbarDims.Size.Y)).Push(gtx.Ops)
	tabsCall.Add(gtx.Ops)
	tabsOffset.Pop()
	toolbarCall.Add(gtx.Ops)
}

func (m *monitorApp) layoutToolbar(gtx layout.Context) layout.Dimensions {
	if m.snapshotClick.Clicked(gtx) && !m.snapshotDialogOpen {
		m.snapshotDialogOpen = true
		m.snapshotUseSelectedRange = false
		m.snapshotIncludeProcesses.Value = false
		m.snapshotIncludeCoreProcesses.Value = false
		m.snapshotIncludeUsers.Value = false
		m.rangeDropdown.open = false
		m.intervalDropdown.open = false
		m.invalidate()
	}
	if m.pauseClick.Clicked(gtx) {
		m.setMetricsPaused(!m.isMetricsPaused())
	}
	if m.themeToggleClick.Clicked(gtx) {
		m.toggleTheme()
	}
	paused := m.isMetricsPaused()
	return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(10), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				m.mu.RLock()
				status := m.status
				errText := m.lastError
				snapshotStatus := m.snapshotStatus
				m.mu.RUnlock()
				text := fmt.Sprintf("Хост: %s · %s", m.cfg.Host, status)
				if errText != "" {
					text += " · " + errText
				}
				children := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Elka Monitoring — "+m.cfg.Title, 15, colorFg)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 12, text)
							label.Color = colorMuted
							label.MaxLines = 1
							return label.Layout(gtx)
						})
					}),
				}
				if snapshotStatus != "" {
					children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						label := material.Label(m.theme, 12, snapshotStatus)
						label.Color = colorMuted
						label.MaxLines = 1
						return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, label.Layout)
					}))
				} else {
					children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
					}))
				}
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				pauseLabel := "Пауза"
				background := colorInput
				textColor := colorFg
				if paused {
					pauseLabel = "Продолжить"
					background = colorWarn
					textColor = colorBg
				}
				btn := material.Button(m.theme, &m.pauseClick, pauseLabel)
				btn.Background = background
				btn.Color = textColor
				btn.TextSize = 12
				btn.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, btn.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				themeLabel := "Светлая тема"
				if m.themeName == themeLight {
					themeLabel = "Тёмная тема"
				}
				btn := material.Button(m.theme, &m.themeToggleClick, themeLabel)
				btn.Background = colorInput
				btn.Color = colorFg
				btn.TextSize = 12
				btn.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}
				return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, btn.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				btn := material.Button(m.theme, &m.snapshotClick, "Снапшот")
				btn.Background = colorAccent
				btn.Color = colorBg
				btn.TextSize = 12
				btn.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}
				return btn.Layout(gtx)
			}),
		)
	})
}

func (m *monitorApp) layoutTabs(gtx layout.Context) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				rect := image.Rectangle{Max: gtx.Constraints.Min}
				radius := gtx.Dp(unit.Dp(14))
				rr := clip.UniformRRect(rect, radius)
				paint.FillShape(gtx.Ops, colorCard, rr.Op(gtx.Ops))
				borderW := float32(gtx.Dp(unit.Dp(1)))
				if borderW < 1 {
					borderW = 1
				}
				paint.FillShape(gtx.Ops, colorGrid, clip.Stroke{Path: rr.Path(gtx.Ops), Width: borderW}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(3), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					children := make([]layout.FlexChild, 0, len(tabTitles)+1)
					for index, title := range tabTitles {
						index := index
						title := title
						children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if m.tabClicks[index].Clicked(gtx) {
								m.activeTab = index
								m.snapshotDialogOpen = false
								m.chart.hoverActive = false
								m.chart.dragging = false
								m.chart.dragChart = ""
								m.rangeDropdown.open = false
								m.intervalDropdown.open = false
							}
							return m.pillButton(gtx, &m.tabClicks[index], title, m.activeTab == index, 13,
								layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(10), Right: unit.Dp(10)},
								color.NRGBA{}, colorInput, colorAccent)
						}))
					}
					children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
					}))
					children = append(children,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.layoutRangeControl(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.layoutIntervalControl(gtx)
							})
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Gap: gtx.Dp(unit.Dp(4))}.Layout(gtx, children...)
				})
			}),
		)
	})
}

func (m *monitorApp) layoutContent(gtx layout.Context) layout.Dimensions {
	if m.snapshotDialogOpen {
		return m.layoutSnapshotDialog(gtx)
	}
	switch m.activeTab {
	case tabOverview:
		return m.layoutOverview(gtx)
	case tabDetails:
		return m.layoutDetails(gtx)
	case tabServices:
		return m.layoutServices(gtx)
	case tabTools:
		return m.layoutTools(gtx)
	case tabThresholds:
		return m.layoutThresholds(gtx)
	case tabContainers:
		return m.layoutContainers(gtx)
	case tabSystem:
		return m.layoutSystem(gtx)
	default:
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
}

func (m *monitorApp) label(gtx layout.Context, text string, size unit.Sp, color color.NRGBA) layout.Dimensions {
	label := material.Label(m.theme, size, text)
	label.Color = color
	label.Font = font.Font{Typeface: m.theme.Face}
	return label.Layout(gtx)
}

func (m *monitorApp) editor(gtx layout.Context, editor *widget.Editor, hint string) layout.Dimensions {
	if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < 1<<30 {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
	}
	style := material.Editor(m.theme, editor, hint)
	style.Color = colorFg
	style.HintColor = colorMuted
	style.TextSize = 14
	style.SelectionColor = colorAccent
	// Give the editor a visible field background.
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			paint.FillShape(gtx.Ops, colorInput, clip.UniformRRect(rect, gtx.Dp(unit.Dp(5))).Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(6)).Layout(gtx, style.Layout)
		}),
	)
}

func (m *monitorApp) card(gtx layout.Context, child layout.Widget) layout.Dimensions {
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			paint.FillShape(gtx.Ops, colorCard, clip.UniformRRect(rect, gtx.Dp(unit.Dp(8))).Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			// The card fills the width it was given even when its content is a short list, so two
			// cards in a dashboard row have the same outer frame instead of shrinking to the text.
			if gtx.Constraints.Max.X > 0 && gtx.Constraints.Max.X < 1<<30 {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
			}
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, child)
		}),
	)
}

func (m *monitorApp) setSnapshotStatus(status string, clearAfter time.Duration) {
	m.mu.Lock()
	m.snapshotStatus = status
	m.snapshotStatusToken++
	token := m.snapshotStatusToken
	m.mu.Unlock()
	m.invalidate()
	if clearAfter <= 0 {
		return
	}
	time.AfterFunc(clearAfter, func() {
		m.mu.Lock()
		if m.snapshotStatusToken == token {
			m.snapshotStatus = ""
		}
		m.mu.Unlock()
		m.invalidate()
	})
}

func (m *monitorApp) takeSnapshot(options SnapshotOptions) {
	m.mu.RLock()
	history := m.history
	historyRange := "Весь буфер"
	if options.UseSelectedRange {
		history, _ = m.chartSeriesWindow(m.history, m.chartNowMs())
		if m.chart.customWindow {
			historyRange = fmt.Sprintf("Выбранный диапазон на графиках: %s–%s",
				time.UnixMilli(m.chart.customStartMs).Format("15:04:05"),
				time.UnixMilli(m.chart.customEndMs).Format("15:04:05"))
		} else {
			historyRange = fmt.Sprintf("Выбранный диапазон на графиках: %s мин", formatMinutes(m.chartMinutes))
		}
	}
	sampleInterval := m.sampleInterval
	if sampleInterval < 1 {
		sampleInterval = 1
	}
	snapshot := Snapshot{
		GeneratedAt:    time.Now().Format(time.RFC3339),
		Host:           m.cfg.Host,
		Title:          m.cfg.Title,
		Range:          historyRange,
		SampleInterval: sampleInterval,
		SampleCount:    len(history),
		BufferLimit:    SampleBufferLimit,
		LogBufferLimit: LogBufferLimit,
		Thresholds:     m.thresholds,
		ServiceLogs:    m.serviceLogLines.Tail(MaxSnapshotToolLines),
		ToolOutput:     m.toolOutput.Tail(MaxSnapshotToolLines),
	}
	if m.hasCurrent {
		current := m.current
		if options.IncludeUsers {
			snapshot.Users = append([]LoggedUser(nil), current.Users...)
		}
		current.Users = nil
		snapshot.Current = &current
		snapshot.PerCore = append([]CoreSample(nil), current.PerCore...)
		snapshot.Disks = append([]DiskSample(nil), current.Disks...)
		snapshot.Interfaces = append([]InterfaceSample(nil), current.Interfaces...)
	}
	snapshot.History = append([]Sample(nil), history...)
	m.mu.RUnlock()

	m.setSnapshotStatus("Выбор папки для снапшота…", 0)
	go func() {
		directory, err := chooseSnapshotDirectory()
		if err != nil {
			m.setSnapshotStatus("Ошибка выбора папки: "+err.Error(), 10*time.Second)
			return
		}
		if directory == "" {
			m.setSnapshotStatus("Сохранение снапшота отменено", 4*time.Second)
			return
		}
		if options.IncludeProcesses || options.IncludeCoreProcesses {
			m.setSnapshotStatus("Получение данных процессов…", 0)
			ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
			defer cancel()
			if options.IncludeProcesses {
				processes, loadErr := loadSystemData(m, ctx, fetchSystemProcesses)
				if loadErr != nil {
					m.setSnapshotStatus("Ошибка снапшота: "+loadErr.Error(), 10*time.Second)
					return
				}
				snapshot.Processes = processes
			}
			if options.IncludeCoreProcesses {
				cores := 1
				if snapshot.Current != nil && snapshot.Current.Cores > 0 {
					cores = snapshot.Current.Cores
				}
				groups, loadErr := loadSystemData(m, ctx, func(ctx context.Context, client *xssh.Client) ([]CoreProcessGroup, error) {
					return listProcessesByCore(ctx, client, cores)
				})
				if loadErr != nil {
					m.setSnapshotStatus("Ошибка снапшота: "+loadErr.Error(), 10*time.Second)
					return
				}
				snapshot.PerCoreProcesses = groups
			}
		}
		_, err = WriteSnapshot(directory, m.cfg.Host, snapshot)
		// Snapshot encoding used a temporary copy of the history and rendered reports. Return
		// those pages to the OS right after the save instead of leaving the helper's RSS elevated.
		debug.FreeOSMemory()
		if err != nil {
			m.setSnapshotStatus("Ошибка снапшота: "+err.Error(), 10*time.Second)
			return
		}
		m.setSnapshotStatus("Снапшот сохранён", 5*time.Second)
	}()
}

// compactHistorySample strips the variable-length detail slices that only the latest sample
// needs. Scalar chart series remain untouched, and DiskIO is kept so the overview can draw a
// latency history graph for every disk device.
func compactHistorySample(sample Sample) Sample {
	sample.PerCore = nil
	sample.Interfaces = nil
	sample.Disks = nil
	sample.Inodes = nil
	sample.Users = nil
	return sample
}

// appendHistorySample keeps a bounded chronological history without allocating a new backing
// array on every sample once the buffer is full.
func appendHistorySample(history []Sample, sample Sample) []Sample {
	if len(history) < SampleBufferLimit {
		return append(history, sample)
	}
	copy(history, history[1:])
	history[len(history)-1] = sample
	return history
}

func (m *monitorApp) syncThresholdEditors() {
	set := func(key string, value float64) {
		if editor, ok := m.thresholdEditors[key]; ok {
			editor.SetText(fmt.Sprintf("%.2f", value))
		}
	}
	t := m.thresholds
	set("cpuWarn", t.CPUWarn)
	set("cpuCrit", t.CPUCrit)
	set("ioWaitWarn", t.IOWaitWarn)
	set("ioWaitCrit", t.IOWaitCrit)
	set("ramWarn", t.RAMWarn)
	set("ramCrit", t.RAMCrit)
	set("swapWarn", t.SwapWarn)
	set("swapCrit", t.SwapCrit)
	set("diskWarn", t.DiskWarn)
	set("diskCrit", t.DiskCrit)
	set("diskAwaitWarn", t.DiskAwaitWarn)
	set("diskAwaitCrit", t.DiskAwaitCrit)
	set("loadWarn", t.LoadPerCoreWarn)
	set("loadCrit", t.LoadPerCoreCrit)
}

func (m *monitorApp) historyCopy() []Sample {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Sample, len(m.history))
	copy(out, m.history)
	return out
}

func (m *monitorApp) formatStatus() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	text := m.status
	if m.hasCurrent {
		text += fmt.Sprintf(" · выборок: %d/%d", len(m.history), SampleBufferLimit)
	}
	return text
}

func (m *monitorApp) statusLine() string {
	return strings.TrimSpace(m.snapshotStatus)
}
