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
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(980, 640)), Source: router.Source()}
	for tab := 0; tab < 5; tab++ {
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
