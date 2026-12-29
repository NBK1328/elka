package monitoring

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

func TestSampleFromRawComputesRatesAndThresholdData(t *testing.T) {
	firstLines := []string{
		"cpu 1000 150 0",
		"core cpu0 500 75 0",
		"core cpu1 500 75 0",
		"load 1.50 1.20 0.80 3/120 1234",
		"uptime 1000",
		"memtotal 2048",
		"memavail 1024",
		"swaptotal 512",
		"swapfree 256",
		"net eth0 1000 500 0 0 0 0",
		"disk 40 100000 40000 /",
		"inode 12 1200 10000 /",
		"diskio sda 100 1000 100 50 500 50 100",
		"diskio sdb 10 0 0 0 0 0 0",
		"openfiles 12000",
		"tcpconns 40",
		"user gatinam pts/0 2026-12-25 06:12 (203.0.113.5)",
		"user root tty1 2026-12-25 05:00",
	}
	secondLines := []string{
		"cpu 1100 170 0",
		"core cpu0 550 85 0",
		"core cpu1 550 85 0",
		"load 2.00 1.40 0.90 4/125 1235",
		"uptime 1001",
		"memtotal 2048",
		"memavail 512",
		"swaptotal 512",
		"swapfree 128",
		"net eth0 3000 1500 2 1 1 2",
		"disk 45 100000 45000 /",
		"inode 15 1500 10000 /",
		"diskio sda 110 1100 120 60 600 70 250",
		"diskio sdb 20 0 100 0 0 0 300",
		"openfiles 12345",
		"tcpconns 42",
		"user gatinam pts/1 2026-12-25 06:40 (203.0.113.5)",
		"user deploy pts/2 2026-12-25 06:45 (10.0.0.7)",
	}
	prev := parseRawSample(firstLines)
	cur := parseRawSample(secondLines)
	if _, ok := sampleFromRaw(prev, prev, false); ok {
		t.Fatal("first sample has no previous counters and should not produce rates")
	}
	sample, ok := sampleFromRaw(cur, prev, true)
	if !ok {
		t.Fatal("expected a sample")
	}
	if sample.Cores != 2 {
		t.Fatalf("expected 2 cores, got %d", sample.Cores)
	}
	if sample.CPU < 19 || sample.CPU > 21 {
		t.Fatalf("expected ~20%% CPU, got %v", sample.CPU)
	}
	if sample.Memory != 75 {
		t.Fatalf("expected 75%% memory, got %v", sample.Memory)
	}
	if sample.Swap != 75 {
		t.Fatalf("expected 75%% swap, got %v", sample.Swap)
	}
	if sample.Disk != 45 {
		t.Fatalf("expected 45%% disk, got %v", sample.Disk)
	}
	if sample.NetworkIn != 2000 || sample.NetworkOut != 1000 {
		t.Fatalf("expected network rates 2000/1000, got %v/%v", sample.NetworkIn, sample.NetworkOut)
	}
	if len(sample.Interfaces) != 1 || sample.Interfaces[0].Name != "eth0" || sample.Interfaces[0].Rx != 2000 {
		t.Fatalf("unexpected interfaces: %+v", sample.Interfaces)
	}
	if sample.NetworkErrors != 3 || sample.NetworkDrops != 3 || sample.Interfaces[0].Errors != 3 || sample.Interfaces[0].Drops != 3 {
		t.Fatalf("unexpected network errors/drops: sample=%v/%v iface=%+v", sample.NetworkErrors, sample.NetworkDrops, sample.Interfaces[0])
	}
	if sample.OpenFiles != 12345 || sample.TCPConnections != 42 {
		t.Fatalf("unexpected file/tcp counters: %v / %v", sample.OpenFiles, sample.TCPConnections)
	}
	if len(sample.Users) != 2 {
		t.Fatalf("expected 2 logged in users, got %+v", sample.Users)
	}
	if sample.Users[0].Name != "gatinam" || sample.Users[0].TTY != "pts/1" || sample.Users[0].From != "203.0.113.5" || sample.Users[0].LoginAt != "2026-12-25 06:40" {
		t.Fatalf("unexpected remote user: %+v", sample.Users[0])
	}
	if sample.Users[1].Name != "deploy" || sample.Users[1].From != "10.0.0.7" {
		t.Fatalf("unexpected second user: %+v", sample.Users[1])
	}
	if len(sample.PerCore) != 2 || sample.PerCore[0].CPU < 19 || sample.PerCore[0].CPU > 21 {
		t.Fatalf("unexpected per-core values: %+v", sample.PerCore)
	}
	if len(sample.Inodes) != 1 || sample.Inodes[0].Mount != "/" || sample.Inodes[0].Percent != 15 || sample.Inodes[0].Used != 1500 || sample.Inodes[0].Total != 10000 {
		t.Fatalf("unexpected inode values: %+v", sample.Inodes)
	}
	if len(sample.DiskIO) != 2 {
		t.Fatalf("expected 2 disk io devices, got %+v", sample.DiskIO)
	}
	if sample.DiskIO[0].Device != "sdb" || sample.DiskIO[1].Device != "sda" {
		t.Fatalf("devices must be sorted by utilization: %+v", sample.DiskIO)
	}
	if sample.DiskIO[1].ReadIOPS != 10 || sample.DiskIO[1].WriteIOPS != 10 || sample.DiskIO[1].AwaitMs != 2 || sample.DiskIO[1].Util != 15 {
		t.Fatalf("unexpected sda io rates: %+v", sample.DiskIO[1])
	}
	if sample.DiskIO[1].ReadBytesPerSec != 51200 || sample.DiskIO[1].WriteBytesPerSec != 51200 {
		t.Fatalf("unexpected sda throughput: %+v", sample.DiskIO[1])
	}
	if sample.DiskAwaitMax != 10 || sample.DiskAwaitAvg != 6 || sample.DiskUtil != 30 {
		t.Fatalf("unexpected aggregate io: max=%v avg=%v util=%v", sample.DiskAwaitMax, sample.DiskAwaitAvg, sample.DiskUtil)
	}
	if sample.DiskReadIOPS != 20 || sample.DiskWriteIOPS != 10 || sample.DiskReadBps != 51200 || sample.DiskWriteBps != 51200 {
		t.Fatalf("unexpected total disk io: %+v", sample)
	}
}

func TestMonitorCollectorCommandCoversCommonMetrics(t *testing.T) {
	for _, needle := range []string{"/proc/diskstats", "/proc/sys/fs/file-nr", "/proc/net/sockstat", "/proc/net/netstat", "/proc/net/snmp", "/proc/pressure", "/proc/sys/kernel/random/entropy_avail", "diskio", "openfiles", "tcpconns", "df -P -i", "who 2>/dev/null", `print "user"`, "ps -eo stat=", `print "memdirty"`, `print "psi"`} {
		if !strings.Contains(buildCollectorCommand(1), needle) {
			t.Fatalf("collector command must include %q", needle)
		}
	}
	if !strings.Contains(buildCollectorCommand(5), "sleep 5") {
		t.Fatal("collector command must honor the selected sampling interval")
	}
	if !strings.Contains(buildCollectorCommand(0), "sleep 1") || !strings.Contains(buildCollectorCommand(99999), "sleep 3600") {
		t.Fatal("collector interval must be clamped safely")
	}
}

func TestParseCoreProcessesFiltersSelectedCore(t *testing.T) {
	output := "  101   2  5.0  1.5  nginx: worker\n  202   3  9.0  2.0  postgres\n  303   2  1.0  0.5  bash\n"
	processes := parseCoreProcesses(output, 2)
	if len(processes) != 2 {
		t.Fatalf("expected 2 processes on core 2, got %+v", processes)
	}
	if processes[0].PID != 101 || processes[0].CPU != 5.0 || processes[0].Name != "nginx: worker" {
		t.Fatalf("unexpected first process: %+v", processes[0])
	}
	if processes[1].PID != 303 {
		t.Fatalf("unexpected second process: %+v", processes[1])
	}
}

func TestParseCoreProcessGroupsIncludesEveryCore(t *testing.T) {
	output := "  101   0  5.0  1.5  nginx: worker\n  202   2  9.0  2.0  postgres\n  303   0  1.0  0.5  bash\n"
	groups := parseCoreProcessGroups(output, 4)
	if len(groups) != 4 {
		t.Fatalf("expected groups for all 4 cores, got %+v", groups)
	}
	for index, group := range groups {
		if group.Core != index || group.Name != fmt.Sprintf("cpu%d", index) {
			t.Fatalf("unexpected group %d: %+v", index, group)
		}
	}
	if len(groups[0].Processes) != 2 || len(groups[1].Processes) != 0 || len(groups[2].Processes) != 1 {
		t.Fatalf("unexpected per-core processes: %+v", groups)
	}
}

func TestMetricsPauseFreezesWindowWhileKeepingConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.connected = true
	m.status = "Подключено"

	m.setMetricsPaused(true)
	m.mu.RLock()
	paused := m.metricsPaused
	frozen := m.pausedWindowEndMs
	status := m.status
	connected := m.connected
	m.mu.RUnlock()
	if !paused || frozen <= 0 || status != "Пауза" || !connected {
		t.Fatalf("unexpected paused state: paused=%v frozen=%d status=%q connected=%v", paused, frozen, status, connected)
	}
	time.Sleep(5 * time.Millisecond)
	if got := m.chartNowMs(); got != frozen {
		t.Fatalf("paused chart window moved: got %d, want %d", got, frozen)
	}

	m.setMetricsPaused(false)
	m.mu.RLock()
	paused = m.metricsPaused
	frozen = m.pausedWindowEndMs
	m.mu.RUnlock()
	if paused || frozen != 0 {
		t.Fatalf("unexpected resumed state: paused=%v frozen=%d", paused, frozen)
	}
	if got := m.chartNowMs(); got <= frozen {
		t.Fatalf("live chart window is not current: %d", got)
	}
}

func TestChartSeriesWindowSupportsCustomSelection(t *testing.T) {
	history := make([]Sample, 0, 10)
	for index := 0; index < 10; index++ {
		history = append(history, Sample{Timestamp: int64(index) * 1000, CPU: float64(index)})
	}
	m := &monitorApp{chartMinutes: 5}
	m.chart.customWindow = true
	m.chart.customStartMs = 2500
	m.chart.customEndMs = 6500

	visible, window := m.chartSeriesWindow(history, 20000)
	if window.startMs != 2500 || window.endMs != 6500 {
		t.Fatalf("unexpected custom window: %+v", window)
	}
	if len(visible) != 4 || visible[0].Timestamp != 3000 || visible[len(visible)-1].Timestamp != 6000 {
		t.Fatalf("unexpected samples in custom window: %+v", visible)
	}

	m.chart.customWindow = false
	visible, window = m.chartSeriesWindow(history, 400000)
	if window.endMs != 400000 || window.startMs != 400000-5*60*1000 {
		t.Fatalf("unexpected live window: %+v", window)
	}
	if len(visible) != 0 {
		t.Fatalf("old samples should be outside live 5 minute window: %+v", visible)
	}
}

func TestChartSeriesBreaksAcrossPauseGap(t *testing.T) {
	history := make([]Sample, 0, 10)
	for index := 0; index < 5; index++ {
		history = append(history, Sample{Timestamp: int64(index) * 1000, CPU: 10})
	}
	for index := 0; index < 5; index++ {
		history = append(history, Sample{Timestamp: 20000 + int64(index)*1000, CPU: 20})
	}
	spec := chartSpec{Title: "CPU", SeriesCount: 1, Series: func(s Sample) [4]float64 { return [4]float64{s.CPU} }}
	window := chartWindow{startMs: 0, endMs: 30000}
	segments := decimateChartSeries(history, spec, 0, window, 500, 2500)
	if len(segments) != 2 {
		t.Fatalf("expected a break across the pause gap, got %d segment(s): %+v", len(segments), segments)
	}
	if segments[0][len(segments[0])-1].timestamp != 4000 || segments[1][0].timestamp != 20000 {
		t.Fatalf("unexpected segment boundaries: %+v", segments)
	}
}

func TestChartPointerMappingUsesPlotBounds(t *testing.T) {
	geom := chartGeometry{left: 100, top: 20, right: 500, bottom: 220}
	window := chartWindow{startMs: 10000, endMs: 50000}
	if got := chartTimeAtX(300, geom, window); got != 30000 {
		t.Fatalf("middle of plot = %d, want 30000", got)
	}
	if got := chartTimeAtX(0, geom, window); got != 10000 {
		t.Fatalf("left clamp = %d, want 10000", got)
	}
	if got := chartTimeAtX(999, geom, window); got != 50000 {
		t.Fatalf("right clamp = %d, want 50000", got)
	}
	if got := chartXAtTime(30000, geom, window); got != 300 {
		t.Fatalf("x at middle = %v, want 300", got)
	}
}

func TestSnapshotStatusAutoClears(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "h", AppDir: t.TempDir()})
	m.setSnapshotStatus("Снапшот сохранён", 20*time.Millisecond)
	m.mu.RLock()
	if m.snapshotStatus == "" {
		m.mu.RUnlock()
		t.Fatal("snapshot status was not set")
	}
	m.mu.RUnlock()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		m.mu.RLock()
		status := m.snapshotStatus
		m.mu.RUnlock()
		if status == "" {
			return
		}
	}
	t.Fatal("snapshot status did not disappear")
}

func TestBuildToolCommandQuotesUserInput(t *testing.T) {
	command, err := buildToolCommand(ToolRequest{
		Tool:        "grep",
		Path:        "/var/log/app.log",
		Pattern:     "it's error",
		Lines:       50,
		FixedString: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, `'it'\''s error'`) {
		t.Fatalf("pattern must be single-quoted safely: %s", command)
	}
	if strings.Contains(command, "rm -rf") {
		t.Fatal("unexpected command injection")
	}

	if _, err := buildToolCommand(ToolRequest{Tool: "grep", Path: "relative.log", Pattern: "x"}); err == nil {
		t.Fatal("relative path must be rejected")
	}
	if _, err := buildToolCommand(ToolRequest{Tool: "tcpdump", Interface: "eth0; reboot"}); err == nil {
		t.Fatal("invalid interface must be rejected")
	}
}

func TestServiceLogsCommandValidatesServiceAndFormat(t *testing.T) {
	command, err := serviceLogsCommand("nginx.service", "json", 1000, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, `sudo -n journalctl -u 'nginx.service'`) || !strings.Contains(command, "-f") || !strings.Contains(command, "-o 'json'") {
		t.Fatalf("unexpected command: %s", command)
	}
	if _, err := serviceLogsCommand("nginx.service; rm -rf /", "short", 100, false); err == nil {
		t.Fatal("invalid unit must be rejected")
	}
	command, _ = serviceLogsCommand("nginx.service", "bogus", 0, false)
	if !strings.Contains(command, "-o 'short-iso'") || !strings.Contains(command, "-n 100") {
		t.Fatalf("bad format/lines must fall back safely: %s", command)
	}
}

func TestSnapshotWritesJSONTextHTML(t *testing.T) {
	dir := t.TempDir()
	history := make([]Sample, 0, 10)
	for i := 0; i < 10; i++ {
		history = append(history, Sample{
			Timestamp: int64(i), CPU: float64(10 + i*5), IOWait: 2, Load1: 1.2, Load5: 1.1, Load15: 1.0,
			Memory: 55, Swap: 10, Disk: 40, NetworkIn: 1000, NetworkOut: 500, Cores: 4, Uptime: 3600,
		})
	}
	current := history[len(history)-1]
	current.NetworkErrors = 1.5
	current.NetworkDrops = 0.5
	current.TCPConnections = 42
	current.OpenFiles = 12345
	current.DiskAwaitMax = 12.5
	current.DiskAwaitAvg = 4.5
	current.DiskReadBps = 2048
	current.DiskWriteBps = 1024
	current.DiskReadIOPS = 10
	current.DiskWriteIOPS = 5
	current.Inodes = []InodeSample{{Mount: "/", Used: 1500, Total: 10000, Percent: 15}}
	current.DiskIO = []DiskIOMetric{{Device: "sda", QueueDepth: 3, ReadIOPS: 10, WriteIOPS: 5, AwaitMs: 12.5, ReadAwaitMs: 15, WriteAwaitMs: 8, Util: 42, ReadBytesPerSec: 2048, WriteBytesPerSec: 1024}}
	current.DiskQueueMax, current.DiskQueueTotal = 3, 3
	current.CPUSystem, current.CPUSoftIRQ, current.CPUSteal = 4.5, 1.5, 0.5
	current.PSICPU, current.PSIMemory, current.PSIIO, current.PSIMemoryFull, current.PSIIOFull = 12.5, 3.5, 1.25, 2, 8.5
	current.MemDirtyBytes, current.MemWritebackBytes, current.MemCachedBytes = 1e6, 2e5, 1e9
	current.MemBuffersBytes, current.MemSlabBytes, current.MemPageTablesBytes = 1e8, 5e8, 2e7
	current.TCPRetransPerSec, current.TCPRetransPercent = 12.5, 0.75
	current.TCPListenOverflowsPerSec, current.TCPListenDropsPerSec, current.TCPEstablished = 1.5, 2.5, 35
	current.EntropyBits, current.ZombieProcesses, current.DStateProcesses = 256, 2, 1
	current.Interfaces = []InterfaceSample{{Name: "eth0", Rx: 1000, Tx: 500, Errors: 2, Drops: 1}}
	current.Users = []LoggedUser{{Name: "gatinam", TTY: "pts/0", LoginAt: "2026-12-25 06:12", From: "203.0.113.5"}, {Name: "root", TTY: "tty1", LoginAt: "2026-12-25 05:00"}}
	snapshot := Snapshot{
		GeneratedAt:    "2026-12-25T12:00:00Z",
		Host:           "prod.example.com",
		Title:          "prod",
		Range:          "Выбранный диапазон на графиках: 5 мин",
		SampleCount:    len(history),
		BufferLimit:    SampleBufferLimit,
		LogBufferLimit: LogBufferLimit,
		Thresholds:     DefaultThresholds(),
		Current:        &current,
		History:        history,
		PerCore:        []CoreSample{{Name: "cpu0", CPU: 55, IOWait: 2}},
		Disks:          []DiskSample{{Mount: "/", UsedBytes: 40, TotalBytes: 100, Percent: 40}},
		Interfaces:     current.Interfaces,
		Users:          current.Users,
		Processes: []SystemProcess{
			{PID: 1, PPID: 0, User: "root", CPU: 0.5, Memory: 0.1, RSSKB: 12000, State: "Ss", Elapsed: "10:00", Command: "/sbin/init"},
		},
		PerCoreProcesses: []CoreProcessGroup{
			{Core: 0, Name: "cpu0", Processes: []CoreProcess{{PID: 1, CPU: 0.5, Memory: 0.1, Name: "/sbin/init"}}},
		},
		ServiceLogs: []string{"line one", "line <two>"},
	}
	files, err := WriteSnapshot(dir, "prod.example.com", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{files.JSON, files.Text, files.HTML} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
	if filepath.Dir(files.JSON) != dir {
		t.Fatalf("snapshot must be saved directly in the chosen directory: got %s", filepath.Dir(files.JSON))
	}
	html, _ := os.ReadFile(files.HTML)
	if !strings.Contains(string(html), "<svg") {
		t.Fatal("HTML snapshot must contain SVG charts")
	}
	if !strings.Contains(string(html), "line &lt;two&gt;") {
		t.Fatal("HTML snapshot must escape log content")
	}
	for _, needle := range []string{"Disk await", "Disk await · sda", "Disk IOPS", "Network errors / drops", "Диски · iostat", "sda", "Использование inode", "TCP-соединения", "Пользователи на сервере", "gatinam", "203.0.113.5", "PSI pressure", "CPU system / softirq / steal", "Disk queue", "TCP retransmits / overflows", "Memory dirty / writeback", "очередь", "Процессы (все)", "Процессы по ядрам CPU", "/sbin/init", "Выбранный диапазон на графиках: 5 мин",
		// Chart legends mirror the in-app legend: series names, latest values and matching colors.
		"RAM 55%", "Swap 10%", "1 мин 1.20", "5 мин 1.10", "15 мин 1.00", "Входящий", "Исходящий",
		"await 12.50 мс", "r_await 15.00 мс", "w_await 8.00 мс", "Ошибки 1.5/с", "Потери 0.5/с",
		"Память 3.5%", "Диск 1.2%", "System 4.5%", "SoftIRQ 1.5%", "Steal 0.5%", "Макс 3", "Всего 3",
		"Retransmits 12.5/с", "Listen overflows 1.5/с", "Dirty", "Writeback", "Чтение", "Запись",
		`class="legend"`, `background:#34d399`, `stroke="#22d3ee"`} {
		if !strings.Contains(string(html), needle) {
			t.Fatalf("HTML snapshot is missing %q", needle)
		}
	}
	text, _ := os.ReadFile(files.Text)
	for _, needle := range []string{"CPU:", "Thresholds", "Disk await", "TCP connections: 42", "Disk iostat", "sda: await 12.5 ms", "Inode usage", "errors 2.0/s, drops 1.0/s", "Active users", "gatinam pts/0 since 2026-12-25 06:12 from 203.0.113.5", "Disk queue: max 3", "PSI (some avg10)", "CPU system/softirq/steal: 4.5% / 1.5% / 0.5%", "Memory detail:", "TCP retrans: 12.5/с (0.8%)", "Entropy: 256 бит, zombies 2, D-state 1", "Range: Выбранный диапазон на графиках: 5 мин", "=== Processes (snapshot) ===", "=== Processes by CPU core (snapshot) ===", "cpu0: 1 process(es)", "/sbin/init"} {
		if !strings.Contains(string(text), needle) {
			t.Fatalf("text report is missing %q:\n%s", needle, text)
		}
	}
}

func TestSnapshotUsersAreOptional(t *testing.T) {
	history := []Sample{{Timestamp: 1, CPU: 10}}
	current := history[0]
	snapshot := Snapshot{
		GeneratedAt: "2026-12-25T12:00:00Z",
		Host:        "prod.example.com",
		Title:       "prod",
		Thresholds:  DefaultThresholds(),
		Current:     &current,
		History:     history,
	}
	text := renderTextSnapshot(snapshot)
	htmlReport := renderHTMLSnapshot(snapshot)
	if strings.Contains(text, "Active users") || strings.Contains(htmlReport, "Пользователи на сервере") {
		t.Fatal("users must not be included in snapshot by default")
	}
}

func TestThresholdNormalization(t *testing.T) {
	thresholds := Thresholds{CPUWarn: 95, CPUCrit: 80}.normalized()
	if thresholds.CPUWarn != 95 || thresholds.CPUCrit != 96 {
		t.Fatalf("critical threshold must exceed warning: %+v", thresholds)
	}
}

func TestAllMonitorPagesLayout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.containersStarted = true
	m.containersLoaded = true
	m.containerRuntime = ContainerRuntime{Kind: "docker", Version: "24.0.7"}
	m.containerLogLines.SetLines([]string{"container line"})
	m.containers = []Container{{ID: "abc123", Name: "web", Image: "nginx", State: "running", HasStats: true, CPU: 5}}
	m.selectedContainerID = "abc123"
	m.selectedContainerName = "web"
	m.systemProcessesLoaded = true
	m.systemPortsLoaded = true
	m.systemTimersLoaded = true
	m.systemProcesses = []SystemProcess{{PID: 1, User: "root", CPU: 0.5, Memory: 0.1, RSSKB: 12000, State: "Ss", Elapsed: "10:00", Command: "/sbin/init"}}
	m.systemPorts = []SystemPort{{Protocol: "tcp", Address: "0.0.0.0", Port: 22, State: "LISTEN", Process: "sshd", PID: 1234}}
	m.systemTimers = []SystemTimer{{Kind: "systemd", Source: "apt-daily.timer", Schedule: "—", Next: "Wed 2026-01-07 06:00:00 UTC", Last: "—", Target: "apt-daily.service"}}
	now := time.Now()
	for i := 0; i < 20; i++ {
		m.history = append(m.history, Sample{Timestamp: now.UnixMilli(), CPU: 20 + float64(i), Memory: 55, Disk: 40, Cores: 4, Load1: 1.2})
	}
	m.current = m.history[len(m.history)-1]
	m.hasCurrent = true
	m.services = []ServiceUnit{{Unit: "nginx.service", Active: "active", Sub: "running", Description: "nginx"}}
	m.serviceClicks = make([]widget.Clickable, 1)
	m.serviceLogLines.SetLines([]string{"line 1", "line 2"})
	m.toolOutput.SetLines([]string{"tool output"})
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{
		Ops:         &ops,
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1280, 860)),
		Source:      router.Source(),
	}
	for tab := 0; tab < len(tabTitles); tab++ {
		m.activeTab = tab
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("tab %d panicked: %v", tab, recovered)
				}
			}()
			m.layout(gtx)
		}()
	}
}

func TestFilterHistoryRangeKeepsSelectedMinutes(t *testing.T) {
	now := time.Now().UnixMilli()
	history := make([]Sample, 0, 300)
	for i := 0; i < 300; i++ {
		history = append(history, Sample{Timestamp: now - int64(299-i)*1000})
	}
	oneMinute := filterHistoryRange(history, 1)
	if len(oneMinute) < 59 || len(oneMinute) > 61 {
		t.Fatalf("expected about 60 samples for 1 minute, got %d", len(oneMinute))
	}
	fiveMinutes := filterHistoryRange(history, 5)
	if len(fiveMinutes) != 300 {
		t.Fatalf("five minutes must cover the whole 300-sample history, got %d", len(fiveMinutes))
	}
}

func TestBuildChartWindowUsesRequestedRangeEvenWithLittleData(t *testing.T) {
	end := time.Now().UnixMilli()
	history := []Sample{
		{Timestamp: end - 10_000, CPU: 10},
		{Timestamp: end - 5_000, CPU: 20},
	}
	visible, window := buildChartWindow(history, 5, end)
	if window.endMs != end || window.startMs != end-5*60*1000 {
		t.Fatalf("unexpected window: %+v (end %d)", window, end)
	}
	if len(visible) != 2 {
		t.Fatalf("expected both recent points in a five-minute window, got %d", len(visible))
	}
	visible, window = buildChartWindow(history, 1, end)
	if len(visible) != 2 || window.endMs-window.startMs != 60*1000 {
		t.Fatalf("one-minute window must resize the axis independently of data: %d points, %+v", len(visible), window)
	}
	oldHistory := []Sample{{Timestamp: end - 120_000, CPU: 30}}
	visible, _ = buildChartWindow(oldHistory, 1, end)
	if len(visible) != 0 {
		t.Fatalf("points outside the selected window must be hidden, got %d", len(visible))
	}
}

func TestCustomRangeAndIntervalParsing(t *testing.T) {
	if minutes, ok := parseRangeMinutes(" 12,5 "); !ok || minutes != 12.5 {
		t.Fatalf("valid custom range rejected: %v %v", minutes, ok)
	}
	for _, value := range []string{"", "0", "1441", "abc", "NaN"} {
		if _, ok := parseRangeMinutes(value); ok {
			t.Fatalf("invalid custom range accepted: %q", value)
		}
	}
	if seconds, ok := parseIntervalSeconds(" 15 "); !ok || seconds != 15 {
		t.Fatalf("valid custom interval rejected: %v %v", seconds, ok)
	}
	for _, value := range []string{"", "0", "3601", "-5", "abc"} {
		if _, ok := parseIntervalSeconds(value); ok {
			t.Fatalf("invalid custom interval accepted: %q", value)
		}
	}
}

func TestChartRangePresetsAndFormatting(t *testing.T) {
	foundDefault := false
	for _, minutes := range chartRangeOptions {
		if minutes == 5 {
			foundDefault = true
		}
		if formatRangeOption(minutes) == "" {
			t.Fatalf("empty label for range option %v", minutes)
		}
	}
	if !foundDefault {
		t.Fatalf("default 5 minute range is missing from dropdown options: %v", chartRangeOptions)
	}
	if got := formatRangeOption(60); got != "1 ч" {
		t.Fatalf("60 minutes formatted as %q", got)
	}
}

func TestParseLoggedUserHandlesLocalAndRemoteSessions(t *testing.T) {
	local, ok := parseLoggedUser("root tty1 2026-12-25 05:00")
	if !ok || local.Name != "root" || local.TTY != "tty1" || local.LoginAt != "2026-12-25 05:00" || local.From != "" {
		t.Fatalf("unexpected local user: ok=%v %+v", ok, local)
	}
	remote, ok := parseLoggedUser("alice pts/5 2026-12-25 06:12 ( 2001:db8::1 )")
	if !ok || remote.Name != "alice" || remote.TTY != "pts/5" || remote.From != "2001:db8::1" || remote.LoginAt != "2026-12-25 06:12" {
		t.Fatalf("unexpected remote user: ok=%v %+v", ok, remote)
	}
	if _, ok := parseLoggedUser("   "); ok {
		t.Fatal("empty line must not produce a user")
	}
}

func TestServiceLogEditorWrapsSelectsAndKeepsFullText(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.activeTab = tabServices
	m.services = []ServiceUnit{{Unit: "nginx.service", Active: "active", Sub: "running", Description: "nginx"}}
	m.selectedService = "nginx.service"
	longLine := strings.Repeat("2026-12-25T06:12:00+00:00 nginx info request completed ", 20)
	lines := []string{longLine, "second line"}
	m.serviceLogLines.SetLines(lines)

	render := func() layout.Context {
		var ops op.Ops
		router := new(input.Router)
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(980, 640)),
			Source:      router.Source(),
		}
		m.layout(gtx)
		return gtx
	}
	gtx := render()
	if !m.serviceLogEditor.ReadOnly || m.serviceLogEditor.SingleLine || m.serviceLogEditor.WrapPolicy != text.WrapGraphemes {
		t.Fatalf("log editor must be read-only, multiline and wrap long log lines: %+v", m.serviceLogEditor)
	}
	if !m.serviceLogEditor.PaintSelectionWhenUnfocused {
		t.Fatal("selection must stay visible when the Copy button takes focus")
	}
	if got, want := m.serviceLogEditor.Text(), strings.Join(lines, "\n"); got != want {
		t.Fatalf("editor must contain the complete log text, got %d chars want %d", len(got), len(want))
	}
	if m.serviceLogEditor.SelectionLen() != 0 {
		t.Fatal("a freshly loaded log must not start with a selection")
	}
	m.serviceLogEditor.SetCaret(0, 9)
	if got, want := m.serviceLogEditor.SelectedText(), longLine[:9]; got != want {
		t.Fatalf("selection copy text mismatch: got %q want %q", got, want)
	}
	m.copyServiceLog(gtx)
	m.mu.RLock()
	copyStatus := m.serviceLogActionStatus
	m.mu.RUnlock()
	if !strings.Contains(copyStatus, "Скопировано") || !strings.Contains(copyStatus, "выделенный фрагмент") {
		t.Fatalf("copy action must report selected fragment: %q", copyStatus)
	}

	// A streaming append must keep the full text and the user's selection offsets.
	m.serviceLogLines.Append("third line")
	render()
	if got, want := m.serviceLogEditor.Text(), strings.Join(append(lines, "third line"), "\n"); got != want {
		t.Fatalf("appended log line is missing from editor")
	}
	if got, want := m.serviceLogEditor.SelectedText(), longLine[:9]; got != want {
		t.Fatalf("selection must survive a log update: got %q want %q", got, want)
	}
	m.selectAllServiceLog()
	if m.serviceLogEditor.SelectionLen() != m.serviceLogEditor.Len() {
		t.Fatalf("select all must select the whole log: selection=%d len=%d", m.serviceLogEditor.SelectionLen(), m.serviceLogEditor.Len())
	}
}

func TestHistoryCompactionAndLogBufferStayBounded(t *testing.T) {
	sample := compactHistorySample(Sample{
		CPU:        12.5,
		PerCore:    []CoreSample{{Name: "cpu0", CPU: 50}},
		Interfaces: []InterfaceSample{{Name: "eth0"}},
		Disks:      []DiskSample{{Mount: "/"}},
		Inodes:     []InodeSample{{Mount: "/"}},
		DiskIO:     []DiskIOMetric{{Device: "sda"}},
		Users:      []LoggedUser{{Name: "root"}},
	})
	if sample.CPU != 12.5 || sample.PerCore != nil || sample.Interfaces != nil || sample.Disks != nil || sample.Inodes != nil || sample.Users != nil {
		t.Fatalf("history sample must keep scalars and drop non-disk details: %+v", sample)
	}
	if len(sample.DiskIO) != 1 || sample.DiskIO[0].Device != "sda" {
		t.Fatalf("history sample must keep per-disk series for disk charts: %+v", sample.DiskIO)
	}
	history := make([]Sample, 0, SampleBufferLimit)
	for index := 0; index < SampleBufferLimit+5; index++ {
		history = appendHistorySample(history, Sample{Timestamp: int64(index), CPU: float64(index)})
	}
	if len(history) != SampleBufferLimit {
		t.Fatalf("history length = %d, want %d", len(history), SampleBufferLimit)
	}
	if history[0].Timestamp != 5 || history[len(history)-1].Timestamp != SampleBufferLimit+4 {
		t.Fatalf("history ring window is wrong: first=%d last=%d", history[0].Timestamp, history[len(history)-1].Timestamp)
	}
	firstBacking := &history[0]
	history = appendHistorySample(history, Sample{Timestamp: 99999})
	if &history[0] != firstBacking {
		t.Fatal("full history must be shifted in place instead of allocating a new backing array")
	}

	buffer := logBuffer{limit: 100}
	for index := 0; index < 500; index++ {
		buffer.Append(strconv.Itoa(index))
	}
	if len(buffer.lines) > buffer.limit+buffer.limit/8 {
		t.Fatalf("log buffer grew beyond bounded slack: %d lines", len(buffer.lines))
	}
	visible := buffer.Visible()
	if len(visible) != 100 || visible[0] != "400" || visible[99] != "499" {
		t.Fatalf("unexpected visible log tail: first=%q last=%q len=%d", visible[0], visible[len(visible)-1], len(visible))
	}
}

func TestClipboardEnvForcesUTF8Locale(t *testing.T) {
	t.Setenv("LANG", "C")
	t.Setenv("LC_ALL", "C")
	env := clipboardUTF8Env()
	foundLang, foundAll := false, false
	for _, entry := range env {
		if entry == "LANG=C" || entry == "LC_ALL=C" {
			t.Fatalf("legacy locale leaked into clipboard environment: %v", env)
		}
		if entry == "LANG=en_US.UTF-8" {
			foundLang = true
		}
		if entry == "LC_ALL=en_US.UTF-8" {
			foundAll = true
		}
	}
	if !foundLang || !foundAll {
		t.Fatalf("clipboard environment is missing UTF-8 locale: %v", env)
	}
}

func TestLogExportHelpers(t *testing.T) {
	if name := defaultLogExportName("nginx.service"); name != "nginx.log" {
		t.Fatalf("unexpected service log name: %q", name)
	}
	bad := defaultLogExportName("bad/unit name.service")
	if bad != "bad_unit_name.log" {
		t.Fatalf("unexpected sanitized service log name: %q", bad)
	}
	if name := defaultContainerLogExportName("abcdef1234567890", "web"); name != "web.log" {
		t.Fatalf("unexpected container log name: %q", name)
	}
	longName := "sedo_jobs.1.pp9lcbbsnvyn@srv-sedo-test2.eivk.mrsk-sk.ru"
	if name := defaultContainerLogExportName("abcdef1234567890", longName); name != "abcdef123456.log" {
		t.Fatalf("long container name must fall back to short container ID: %q", name)
	}
	if got := appleScriptQuoted(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatalf("unexpected AppleScript quoting: %s", got)
	}
}

func TestSampleIntervalSelectionClampsAndStoresValue(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	if m.sampleIntervalSeconds() != 1 {
		t.Fatalf("default sampling interval must be 1s, got %d", m.sampleIntervalSeconds())
	}
	m.setSampleInterval(5)
	if got := m.sampleIntervalSeconds(); got != 5 {
		t.Fatalf("selected sampling interval was not applied: %d", got)
	}
	m.setSampleInterval(0)
	if got := m.sampleIntervalSeconds(); got != 1 {
		t.Fatalf("sampling interval must clamp to 1s, got %d", got)
	}
	m.setSampleInterval(99999)
	if got := m.sampleIntervalSeconds(); got != 3600 {
		t.Fatalf("sampling interval must clamp to 3600s, got %d", got)
	}
}

func TestSampleFromRawAdditionalMetrics(t *testing.T) {
	firstLines := []string{
		"cpu 1000 400 100 50 10 20 30",
		"core cpu0 500 200 50",
		"core cpu1 500 200 50",
		"load 1.00 0.90 0.80 2/150 1234",
		"uptime 1000",
		"memtotal 2048",
		"memavail 1024",
		"swaptotal 512",
		"swapfree 256",
		"memdirty 100",
		"memwriteback 50",
		"memcached 400",
		"membuffers 20",
		"memslab 300",
		"mempagetables 10",
		"psi cpu 5.5",
		"psi memory 2.25",
		"psi io 1.5",
		"psifull memory 1.0",
		"psifull io 0.75",
		"entropy 256",
		"proczombie 2",
		"procdstate 1",
		"netheader Tcp: CurrEstab OutSegs RetransSegs",
		"netvalues Tcp: 10 1000 5",
		"netheader TcpExt: ListenOverflows ListenDrops",
		"netvalues TcpExt: 2 4",
		"diskio sda 100 1000 100 50 500 50 100 2",
		"diskio sdb 10 100 10 0 0 0 10 1",
	}
	secondLines := []string{
		"cpu 1100 440 105 60 10 25 35",
		"core cpu0 550 220 52",
		"core cpu1 550 220 55",
		"load 1.10 0.95 0.82 3/155 1235",
		"uptime 1001",
		"memtotal 2048",
		"memavail 1024",
		"swaptotal 512",
		"swapfree 256",
		"memdirty 200",
		"memwriteback 80",
		"memcached 500",
		"membuffers 30",
		"memslab 350",
		"mempagetables 15",
		"psi cpu 6.5",
		"psi memory 3.25",
		"psi io 2.5",
		"psifull memory 1.5",
		"psifull io 1.25",
		"entropy 300",
		"proczombie 4",
		"procdstate 2",
		"netheader Tcp: CurrEstab OutSegs RetransSegs",
		"netvalues Tcp: 12 2000 15",
		"netheader TcpExt: ListenOverflows ListenDrops",
		"netvalues TcpExt: 5 9",
		"diskio sda 110 1100 120 60 600 70 250 7",
		"diskio sdb 10 100 10 0 0 0 10 3",
	}
	prev := parseRawSample(firstLines)
	cur := parseRawSample(secondLines)
	sample, ok := sampleFromRaw(cur, prev, true)
	if !ok {
		t.Fatal("expected a sample")
	}
	if sample.CPUSystem != 10 || sample.CPUSoftIRQ != 5 || sample.CPUSteal != 5 {
		t.Fatalf("unexpected cpu details: system=%v softirq=%v steal=%v", sample.CPUSystem, sample.CPUSoftIRQ, sample.CPUSteal)
	}
	if sample.PSICPU != 6.5 || sample.PSIMemory != 3.25 || sample.PSIIO != 2.5 || sample.PSIMemoryFull != 1.5 || sample.PSIIOFull != 1.25 {
		t.Fatalf("unexpected PSI: %+v", sample)
	}
	if sample.MemDirtyBytes != 200*1024 || sample.MemWritebackBytes != 80*1024 || sample.MemCachedBytes != 500*1024 ||
		sample.MemBuffersBytes != 30*1024 || sample.MemSlabBytes != 350*1024 || sample.MemPageTablesBytes != 15*1024 {
		t.Fatalf("unexpected memory details: dirty=%v writeback=%v cached=%v buffers=%v slab=%v pagetables=%v",
			sample.MemDirtyBytes, sample.MemWritebackBytes, sample.MemCachedBytes, sample.MemBuffersBytes, sample.MemSlabBytes, sample.MemPageTablesBytes)
	}
	if sample.TCPRetransPerSec != 10 || sample.TCPRetransPercent != 1 || sample.TCPListenOverflowsPerSec != 3 || sample.TCPListenDropsPerSec != 5 || sample.TCPEstablished != 12 {
		t.Fatalf("unexpected TCP stats: retrans=%v pct=%v overflows=%v drops=%v estab=%v",
			sample.TCPRetransPerSec, sample.TCPRetransPercent, sample.TCPListenOverflowsPerSec, sample.TCPListenDropsPerSec, sample.TCPEstablished)
	}
	if sample.DiskQueueMax != 7 || sample.DiskQueueTotal != 10 {
		t.Fatalf("unexpected disk queue: max=%v total=%v", sample.DiskQueueMax, sample.DiskQueueTotal)
	}
	if len(sample.DiskIO) != 2 {
		t.Fatalf("expected two devices with queue data, got %+v", sample.DiskIO)
	}
	foundSDA := false
	for _, disk := range sample.DiskIO {
		if disk.Device == "sda" && disk.QueueDepth != 7 {
			t.Fatalf("unexpected sda queue depth: %+v", disk)
		}
		if disk.Device == "sda" {
			foundSDA = true
		}
	}
	if !foundSDA {
		t.Fatal("sda missing from disk IO metrics")
	}
	if sample.EntropyBits != 300 || sample.ZombieProcesses != 4 || sample.DStateProcesses != 2 {
		t.Fatalf("unexpected extras: entropy=%v zombies=%v dstate=%v", sample.EntropyBits, sample.ZombieProcesses, sample.DStateProcesses)
	}
}
