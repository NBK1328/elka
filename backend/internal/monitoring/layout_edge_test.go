package monitoring

import (
	"context"
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestLayoutEdgeSamples(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "edge", Host: "h", AppDir: t.TempDir()})
	m.containersStarted = true
	m.containersLoaded = true
	m.containerRuntime = ContainerRuntime{Kind: "docker", Version: "24.0.7", ComposeVersion: "2.24.6", SwarmState: "active", SwarmManager: true}
	m.containers = []Container{
		{ID: "abcdef1234567890", Name: "web", Image: "nginx:latest", State: "running", Status: "Up 2 hours (healthy)", Health: "healthy", Ports: "0.0.0.0:80->80/tcp", RunningFor: "2 hours", ComposeProject: "shop", ComposeService: "web", HasInspect: true, StartedAt: time.Now().Add(-2 * time.Hour).Format(time.RFC3339Nano), RestartCount: 3, RestartPolicy: "unless-stopped", HasStats: true, CPU: 12.5, MemBytes: 50 * 1024 * 1024, MemLimit: 1024 * 1024 * 1024, MemPercent: 4.9, NetRxPerSec: 1200, NetTxPerSec: 3400, BlockReadPerSec: 1000, BlockWritePerSec: 2000, PIDs: 4},
		{ID: "fedcba0987654321", Name: "db", Image: "postgres:16", State: "exited", Status: "Exited (0) 1 hour ago", ComposeProject: "shop", ComposeService: "db"},
	}
	m.selectedContainerID = "abcdef1234567890"
	m.selectedContainerName = "web"
	m.selectedContainerDetails = ContainerDetails{ID: "abcdef1234567890", Running: true, Status: "running", StartedAt: time.Now().Add(-2 * time.Hour).Format(time.RFC3339Nano), RestartCount: 2, RestartPolicy: "unless-stopped", PID: 123, Mounts: 2, Networks: []string{"shop_default"}}
	m.containerCopyStatus = "Скопировано: тест"
	m.containerHistory["abcdef1234567890"] = []ContainerSample{{Timestamp: time.Now().Add(-3 * time.Second).UnixMilli(), CPU: 10, MemPercent: 4}, {Timestamp: time.Now().UnixMilli(), CPU: 12.5, MemPercent: 4.9}}
	m.containerLogLines.SetLines([]string{"container log one", "container log two"})
	m.composeProjects = []ComposeProject{{Name: "shop", Status: "running(1)", ConfigFiles: "/srv/shop/compose.yml", Total: 2, Running: 1, Services: []ComposeService{{Name: "web", Total: 1, Running: 1}, {Name: "db", Total: 1, Running: 0}}}}
	m.swarmServices = []SwarmService{{ID: "svc1", Name: "api", Mode: "replicated", Replicas: "2/2", Image: "api:latest", Ports: "80"}}
	m.swarmNodes = []SwarmNode{{Hostname: "node-1", Status: "Ready", Availability: "Active", ManagerStatus: "Leader", EngineVersion: "24.0.7"}}
	m.swarmStacks = []SwarmStack{{Name: "prod", Services: "2", Orchestrator: "swarm"}}
	sample := Sample{CPU: -1, IOWait: -1, Load1: -1, Load5: -1, Load15: -1, Memory: -1, Swap: -1, Disk: -1, NetworkIn: -1, NetworkOut: -1, Uptime: -1, ProcessesRunning: -1, ProcessesTotal: -1, Cores: 1}
	cores := make([]CoreSample, 64)
	for i := range cores {
		cores[i] = CoreSample{Name: "cpu" + string(rune('0'+i%10)), CPU: float64(i % 101), IOWait: 0}
	}
	sample.PerCore = cores
	sample.Disks = []DiskSample{{Mount: "/", UsedBytes: 0, TotalBytes: 0, Percent: -1}, {Mount: "/a b c", UsedBytes: 1, TotalBytes: 2, Percent: 120}}
	sample.Inodes = []InodeSample{{Mount: "/", Used: 0, Total: 0, Percent: -1}, {Mount: "/a b c", Used: 10, Total: 100, Percent: 110}}
	sample.DiskIO = []DiskIOMetric{
		{Device: "sda", QueueDepth: 5, ReadIOPS: 12.5, WriteIOPS: 3, AwaitMs: 150, ReadAwaitMs: 200, WriteAwaitMs: 50, Util: 99, ReadBytesPerSec: 1e9, WriteBytesPerSec: 2e6},
		{Device: "nvme0n1", QueueDepth: 0, ReadIOPS: 0, WriteIOPS: 0, AwaitMs: 0, Util: 0},
	}
	sample.DiskReadBps, sample.DiskWriteBps = 1e9, 2e6
	sample.DiskReadIOPS, sample.DiskWriteIOPS = 12.5, 3
	sample.DiskAwaitMax, sample.DiskAwaitAvg, sample.DiskUtil = 150, 75, 99
	sample.DiskQueueMax, sample.DiskQueueTotal = 5, 5
	sample.NetworkErrors, sample.NetworkDrops = 12.5, 3.5
	sample.OpenFiles, sample.TCPConnections = 12345, 42
	sample.CPUSystem, sample.CPUSoftIRQ, sample.CPUSteal = 4.5, 1.5, 0.5
	sample.PSICPU, sample.PSIMemory, sample.PSIIO, sample.PSIMemoryFull, sample.PSIIOFull = 12.5, 3.5, 1.25, 2.0, 8.5
	sample.MemDirtyBytes, sample.MemWritebackBytes, sample.MemCachedBytes = 1e6, 2e5, 1e9
	sample.MemBuffersBytes, sample.MemSlabBytes, sample.MemPageTablesBytes = 1e8, 5e8, 2e7
	sample.TCPRetransPerSec, sample.TCPRetransPercent = 12.5, 0.75
	sample.TCPListenOverflowsPerSec, sample.TCPListenDropsPerSec, sample.TCPEstablished = 1.5, 2.5, 35
	sample.EntropyBits, sample.ZombieProcesses, sample.DStateProcesses = 256, 2, 1
	sample.Users = []LoggedUser{
		{Name: "gatinam", TTY: "pts/0", LoginAt: "2026-12-25 06:12", From: "203.0.113.5"},
		{Name: "root", TTY: "tty1", LoginAt: "2026-12-25 05:00"},
		{Name: "deploy", TTY: "pts/1", LoginAt: "2026-12-25 06:45", From: "10.0.0.7"},
	}
	for i := 0; i < 30; i++ {
		sample.Interfaces = append(sample.Interfaces, InterfaceSample{Name: "eth" + string(rune('a'+i%26)), Rx: -1, Tx: float64(i * 1e9), Errors: float64(i), Drops: float64(i) / 2})
	}
	m.current = sample
	m.hasCurrent = true
	for i := 0; i < 3; i++ {
		m.history = append(m.history, sample)
	}
	m.history = append(m.history, Sample{CPU: 100, IOWait: 100, Load1: 1000, Load5: 1, Load15: 2, Memory: 100, Swap: 100, Disk: 100, Cores: 64, PerCore: cores})
	m.systemProcessesLoaded = true
	m.systemPortsLoaded = true
	m.systemTimersLoaded = true
	m.systemProcesses = []SystemProcess{
		{PID: 1, PPID: 0, User: "root", CPU: 0.5, Memory: 0.1, RSSKB: 12000, State: "Ss", Elapsed: "10-02:03:04", Command: "/sbin/init"},
		{PID: 4242, PPID: 1, User: "www-data", CPU: 12.5, Memory: 3.4, RSSKB: 102400, State: "Sl", Elapsed: "02:15", Command: "nginx: worker process"},
	}
	m.systemPorts = []SystemPort{{Protocol: "tcp", Address: "0.0.0.0", Port: 22, State: "LISTEN", Process: "sshd", PID: 1234}, {Protocol: "udp", Address: "127.0.0.53", Port: 53, State: "UNCONN", Process: "systemd-resolve", PID: 700}}
	m.systemTimers = []SystemTimer{
		{Kind: "systemd", Source: "apt-daily.timer", Schedule: "—", Next: "Wed 2026-01-07 06:00:00 UTC", Last: "Tue 2026-01-06 06:00:00 UTC", Target: "apt-daily.service"},
		{Kind: "cron", Source: "crontab (root)", Schedule: "0 3 * * *", Next: "—", Last: "—", Target: "/usr/bin/backup.sh"},
	}
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(980, 640)), Source: router.Source()}
	for tab := 0; tab < len(tabTitles); tab++ {
		m.activeTab = tab
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("tab %d panic: %v", tab, r)
				}
			}()
			m.layout(gtx)
		}()
	}
	m.snapshotDialogOpen = true
	m.layout(gtx)
	m.snapshotDialogOpen = false
	m.rangeDropdown.open = true
	m.rangeDropdown.custom = true
	m.layout(gtx)
	m.rangeDropdown.open = false
	m.rangeDropdown.custom = false
	m.intervalDropdown.open = true
	m.intervalDropdown.custom = true
	m.layout(gtx)
	m.intervalDropdown.open = false
	m.intervalDropdown.custom = false
	for subtab := 0; subtab <= 2; subtab++ {
		m.activeTab = tabSystem
		m.systemSubtabs = subtab
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("system subtab %d panic: %v", subtab, r)
				}
			}()
			m.layout(gtx)
		}()
	}
	m.activeTab = tabSystem
	m.systemSubtabs = systemSubtabTimers
	m.systemSelectedTimerKey = systemTimerKey(m.systemTimers[1])
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("system timer detail panic: %v", r)
			}
		}()
		m.layout(gtx)
	}()
	for subtab := 1; subtab <= 2; subtab++ {
		m.activeTab = tabContainers
		m.containerSubtabs = subtab
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("containers subtab %d panic: %v", subtab, r)
				}
			}()
			m.layout(gtx)
		}()
	}
	// The details page also renders the lazily loaded per-core process card once a core is chosen.
	m.coreProcessesCore = 0
	m.coreProcessesName = "cpu0"
	m.coreProcesses = []CoreProcess{{PID: 1, CPU: 12.5, Memory: 3.5, Name: "/sbin/init"}, {PID: 42, CPU: 1, Memory: 0.5, Name: "nginx: worker process"}}
	m.activeTab = tabDetails
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("details with core processes panicked: %v", r)
			}
		}()
		m.layout(gtx)
	}()
}

func TestLayoutAllSeriesMissing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "edge", Host: "h", AppDir: t.TempDir()})
	sample := Sample{CPU: 10, IOWait: -1, Load1: 1, Load5: 1, Load15: 1, Memory: 50, Swap: -1, Disk: 40, NetworkIn: -1, NetworkOut: -1, Cores: 1, Uptime: 10}
	for i := 0; i < 5; i++ {
		sample.Timestamp = time.Now().Add(time.Duration(i-5) * time.Second).UnixMilli()
		m.history = append(m.history, sample)
	}
	m.current = sample
	m.hasCurrent = true
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 860)), Source: router.Source()}
	for tab := 0; tab < 2; tab++ {
		m.activeTab = tab
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("tab %d panic: %v", tab, r)
				}
			}()
			m.layout(gtx)
		}()
	}
}

func TestLayoutContainersWithoutRuntime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "edge", Host: "h", AppDir: t.TempDir()})
	m.activeTab = tabContainers
	m.containersStarted = true
	m.containersLoaded = true
	m.containerRuntime = ContainerRuntime{}
	m.containersError = "Docker и Podman не найдены на сервере"
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(980, 640)), Source: router.Source()}
	for subtab := 0; subtab <= 2; subtab++ {
		m.containerSubtabs = subtab
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("containers without runtime, subtab %d panic: %v", subtab, r)
				}
			}()
			m.layout(gtx)
		}()
	}
}
