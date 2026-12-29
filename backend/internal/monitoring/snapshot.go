package monitoring

import (
	"encoding/json"
	"fmt"
	"html"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type CoreProcessGroup struct {
	Core      int           `json:"core"`
	Name      string        `json:"name,omitempty"`
	Processes []CoreProcess `json:"processes"`
}

type Snapshot struct {
	GeneratedAt      string             `json:"generatedAt"`
	Host             string             `json:"host"`
	Title            string             `json:"title"`
	Range            string             `json:"range,omitempty"`
	SampleInterval   int                `json:"sampleInterval,omitempty"`
	SampleCount      int                `json:"sampleCount"`
	BufferLimit      int                `json:"bufferLimit"`
	LogBufferLimit   int                `json:"logBufferLimit"`
	Thresholds       Thresholds         `json:"thresholds"`
	Current          *Sample            `json:"current,omitempty"`
	History          []Sample           `json:"history,omitempty"`
	PerCore          []CoreSample       `json:"perCore,omitempty"`
	Disks            []DiskSample       `json:"disks,omitempty"`
	Interfaces       []InterfaceSample  `json:"interfaces,omitempty"`
	Users            []LoggedUser       `json:"users,omitempty"`
	Processes        []SystemProcess    `json:"processes,omitempty"`
	PerCoreProcesses []CoreProcessGroup `json:"perCoreProcesses,omitempty"`
	ServiceLogs      []string           `json:"serviceLogs,omitempty"`
	ToolOutput       []string           `json:"toolOutput,omitempty"`
}

type SnapshotFiles struct {
	JSON string
	Text string
	HTML string
}

// WriteSnapshot saves the JSON, text report and HTML chart report directly into the folder the
// user selected. There is no implicit default directory: the dialog is always shown first.
func WriteSnapshot(directory, host string, snapshot Snapshot) (SnapshotFiles, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return SnapshotFiles{}, fmt.Errorf("snapshot directory is required")
	}
	dir := directory
	if err := os.MkdirAll(dir, 0700); err != nil {
		return SnapshotFiles{}, fmt.Errorf("create snapshot directory: %w", err)
	}
	now := time.Now()
	safeHost := sanitizeExportName(host, 32)
	if safeHost == "" {
		safeHost = "server"
	}
	base := fmt.Sprintf("monitor-%s-%s", safeHost, now.Format("20060102-150405"))
	files := SnapshotFiles{
		JSON: filepath.Join(dir, base+".json"),
		Text: filepath.Join(dir, base+".txt"),
		HTML: filepath.Join(dir, base+".html"),
	}
	jsonFile, err := os.OpenFile(files.JSON, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return SnapshotFiles{}, err
	}
	encoder := json.NewEncoder(jsonFile)
	encoder.SetIndent("", "  ")
	encodeErr := encoder.Encode(snapshot)
	closeErr := jsonFile.Close()
	if encodeErr != nil {
		return SnapshotFiles{}, encodeErr
	}
	if closeErr != nil {
		return SnapshotFiles{}, closeErr
	}
	if err := os.WriteFile(files.Text, []byte(renderTextSnapshot(snapshot)), 0600); err != nil {
		return SnapshotFiles{}, err
	}
	if err := os.WriteFile(files.HTML, []byte(renderHTMLSnapshot(snapshot)), 0600); err != nil {
		return SnapshotFiles{}, err
	}
	return files, nil
}

func formatPercent(value float64) string {
	if value < 0 {
		return "—"
	}
	if value >= 10 {
		return fmt.Sprintf("%.0f%%", value)
	}
	return fmt.Sprintf("%.1f%%", value)
}

func formatLoad(value float64) string {
	if value < 0 {
		return "—"
	}
	if value >= 10 {
		return fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%.2f", value)
}

func formatBytes(value float64) string {
	if value < 0 {
		return "—"
	}
	units := []string{"Б", "КБ", "МБ", "ГБ", "ТБ"}
	index := 0
	for value >= 1024 && index < len(units)-1 {
		value /= 1024
		index++
	}
	if index == 0 {
		return fmt.Sprintf("%.0f %s", value, units[index])
	}
	return fmt.Sprintf("%.1f %s", value, units[index])
}

func formatRate(value float64) string {
	if value < 0 {
		return "—"
	}
	return formatBytes(value) + "/с"
}

func formatPerSecond(value float64) string {
	if value < 0 {
		return "—"
	}
	if value >= 100 {
		return fmt.Sprintf("%.0f/с", value)
	}
	return fmt.Sprintf("%.1f/с", value)
}

func formatCount(value float64) string {
	if value < 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f", value)
}

func formatEntropy(value float64) string {
	if value < 0 {
		return "—"
	}
	return fmt.Sprintf("%.0f бит", value)
}

func formatUptime(seconds float64) string {
	if seconds < 0 {
		return "—"
	}
	total := int64(seconds)
	days := total / 86400
	hours := (total % 86400) / 3600
	minutes := (total % 3600) / 60
	if days > 0 {
		return fmt.Sprintf("%dд %dч", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dч %dм", hours, minutes)
	}
	return fmt.Sprintf("%dм", minutes)
}

func renderTextSnapshot(snapshot Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Elka monitoring snapshot\n")
	fmt.Fprintf(&b, "Host: %s\n", snapshot.Host)
	fmt.Fprintf(&b, "Title: %s\n", snapshot.Title)
	fmt.Fprintf(&b, "Generated: %s\n", snapshot.GeneratedAt)
	if snapshot.Range != "" {
		fmt.Fprintf(&b, "Range: %s\n", snapshot.Range)
	}
	fmt.Fprintf(&b, "Samples kept: %d / %d\n", snapshot.SampleCount, snapshot.BufferLimit)
	fmt.Fprintf(&b, "Log buffer limit: %d lines\n", snapshot.LogBufferLimit)
	fmt.Fprintf(&b, "\n=== Thresholds ===\n")
	fmt.Fprintf(&b, "CPU: warn %.0f%%, crit %.0f%%\n", snapshot.Thresholds.CPUWarn, snapshot.Thresholds.CPUCrit)
	fmt.Fprintf(&b, "IOWait: warn %.0f%%, crit %.0f%%\n", snapshot.Thresholds.IOWaitWarn, snapshot.Thresholds.IOWaitCrit)
	fmt.Fprintf(&b, "RAM: warn %.0f%%, crit %.0f%%\n", snapshot.Thresholds.RAMWarn, snapshot.Thresholds.RAMCrit)
	fmt.Fprintf(&b, "Swap: warn %.0f%%, crit %.0f%%\n", snapshot.Thresholds.SwapWarn, snapshot.Thresholds.SwapCrit)
	fmt.Fprintf(&b, "Disk: warn %.0f%%, crit %.0f%%\n", snapshot.Thresholds.DiskWarn, snapshot.Thresholds.DiskCrit)
	fmt.Fprintf(&b, "Disk await: warn %.1f ms, crit %.1f ms\n", snapshot.Thresholds.DiskAwaitWarn, snapshot.Thresholds.DiskAwaitCrit)
	cores := 1
	if snapshot.Current != nil && snapshot.Current.Cores > 0 {
		cores = snapshot.Current.Cores
	}
	fmt.Fprintf(&b, "Load per core: warn %.2f (%.1f), crit %.2f (%.1f) [cores: %d]\n",
		snapshot.Thresholds.LoadPerCoreWarn, snapshot.Thresholds.LoadPerCoreWarn*float64(cores),
		snapshot.Thresholds.LoadPerCoreCrit, snapshot.Thresholds.LoadPerCoreCrit*float64(cores), cores)

	if snapshot.Current != nil {
		s := snapshot.Current
		b.WriteString("\n=== Current ===\n")
		fmt.Fprintf(&b, "CPU: %s (IOWait %s)\n", formatPercent(s.CPU), formatPercent(s.IOWait))
		fmt.Fprintf(&b, "Load: %s / %s / %s\n", formatLoad(s.Load1), formatLoad(s.Load5), formatLoad(s.Load15))
		fmt.Fprintf(&b, "RAM: %s of %s\n", formatPercent(s.Memory), formatBytes(s.MemTotalBytes))
		fmt.Fprintf(&b, "Swap: %s of %s\n", formatPercent(s.Swap), formatBytes(s.SwapTotalBytes))
		fmt.Fprintf(&b, "Disk (/): %s\n", formatPercent(s.Disk))
		fmt.Fprintf(&b, "Network: in %s, out %s\n", formatRate(s.NetworkIn), formatRate(s.NetworkOut))
		fmt.Fprintf(&b, "Network errors/drops: %.1f / %.1f per second\n", s.NetworkErrors, s.NetworkDrops)
		fmt.Fprintf(&b, "TCP connections: %.0f\n", s.TCPConnections)
		fmt.Fprintf(&b, "Open files: %.0f\n", s.OpenFiles)
		fmt.Fprintf(&b, "Disk await: max %.1f ms, avg %.1f ms\n", s.DiskAwaitMax, s.DiskAwaitAvg)
		fmt.Fprintf(&b, "Disk throughput: read %s, write %s\n", formatRate(s.DiskReadBps), formatRate(s.DiskWriteBps))
		fmt.Fprintf(&b, "Disk IOPS: read %.1f, write %.1f\n", s.DiskReadIOPS, s.DiskWriteIOPS)
		fmt.Fprintf(&b, "Disk queue: max %s, total %s\n", formatCount(s.DiskQueueMax), formatCount(s.DiskQueueTotal))
		fmt.Fprintf(&b, "CPU system/softirq/steal: %s / %s / %s\n", formatPercent(s.CPUSystem), formatPercent(s.CPUSoftIRQ), formatPercent(s.CPUSteal))
		fmt.Fprintf(&b, "PSI (some avg10): CPU %s, memory %s, IO %s; full memory %s, IO %s\n",
			formatPercent(s.PSICPU), formatPercent(s.PSIMemory), formatPercent(s.PSIIO), formatPercent(s.PSIMemoryFull), formatPercent(s.PSIIOFull))
		fmt.Fprintf(&b, "Memory detail: dirty %s, writeback %s, cached %s, buffers %s, slab %s, pagetables %s\n",
			formatBytes(s.MemDirtyBytes), formatBytes(s.MemWritebackBytes), formatBytes(s.MemCachedBytes), formatBytes(s.MemBuffersBytes), formatBytes(s.MemSlabBytes), formatBytes(s.MemPageTablesBytes))
		fmt.Fprintf(&b, "TCP retrans: %s (%s), listen overflows %s, drops %s, established %s\n",
			formatPerSecond(s.TCPRetransPerSec), formatPercent(s.TCPRetransPercent), formatPerSecond(s.TCPListenOverflowsPerSec), formatPerSecond(s.TCPListenDropsPerSec), formatCount(s.TCPEstablished))
		fmt.Fprintf(&b, "Entropy: %s, zombies %s, D-state %s\n", formatEntropy(s.EntropyBits), formatCount(s.ZombieProcesses), formatCount(s.DStateProcesses))
		fmt.Fprintf(&b, "Processes: %.0f running / %.0f total\n", s.ProcessesRunning, s.ProcessesTotal)
		fmt.Fprintf(&b, "Uptime: %s\n", formatUptime(s.Uptime))
	}

	if len(snapshot.History) > 0 {
		b.WriteString("\n=== Summary over buffer ===\n")
		writeSummary := func(name string, value func(Sample) float64, format func(float64) string) {
			min, max, sum, count := math.Inf(1), math.Inf(-1), 0.0, 0
			for _, sample := range snapshot.History {
				v := value(sample)
				if v < 0 {
					continue
				}
				min = math.Min(min, v)
				max = math.Max(max, v)
				sum += v
				count++
			}
			if count == 0 {
				return
			}
			fmt.Fprintf(&b, "%s: min %s, avg %s, max %s\n", name, format(min), format(sum/float64(count)), format(max))
		}
		writeSummary("CPU", func(s Sample) float64 { return s.CPU }, formatPercent)
		writeSummary("IOWait", func(s Sample) float64 { return s.IOWait }, formatPercent)
		writeSummary("Load1", func(s Sample) float64 { return s.Load1 }, formatLoad)
		writeSummary("RAM", func(s Sample) float64 { return s.Memory }, formatPercent)
		writeSummary("Swap", func(s Sample) float64 { return s.Swap }, formatPercent)
		writeSummary("Disk", func(s Sample) float64 { return s.Disk }, formatPercent)
		writeSummary("NetIn", func(s Sample) float64 { return s.NetworkIn }, formatRate)
		writeSummary("NetOut", func(s Sample) float64 { return s.NetworkOut }, formatRate)
		writeSummary("NetErrors", func(s Sample) float64 { return s.NetworkErrors }, func(v float64) string { return fmt.Sprintf("%.1f/с", v) })
		writeSummary("NetDrops", func(s Sample) float64 { return s.NetworkDrops }, func(v float64) string { return fmt.Sprintf("%.1f/с", v) })
		writeSummary("DiskAwaitMax", func(s Sample) float64 { return s.DiskAwaitMax }, func(v float64) string { return fmt.Sprintf("%.1f мс", v) })
		writeSummary("DiskRead", func(s Sample) float64 { return s.DiskReadBps }, formatRate)
		writeSummary("DiskWrite", func(s Sample) float64 { return s.DiskWriteBps }, formatRate)
		writeSummary("DiskReadIOPS", func(s Sample) float64 { return s.DiskReadIOPS }, func(v float64) string { return fmt.Sprintf("%.1f", v) })
		writeSummary("DiskWriteIOPS", func(s Sample) float64 { return s.DiskWriteIOPS }, func(v float64) string { return fmt.Sprintf("%.1f", v) })
		writeSummary("TCPConnections", func(s Sample) float64 { return s.TCPConnections }, func(v float64) string { return fmt.Sprintf("%.0f", v) })
		writeSummary("OpenFiles", func(s Sample) float64 { return s.OpenFiles }, func(v float64) string { return fmt.Sprintf("%.0f", v) })
		writeSummary("PSICPU", func(s Sample) float64 { return s.PSICPU }, formatPercent)
		writeSummary("PSIMemory", func(s Sample) float64 { return s.PSIMemory }, formatPercent)
		writeSummary("PSIIO", func(s Sample) float64 { return s.PSIIO }, formatPercent)
		writeSummary("CPUSystem", func(s Sample) float64 { return s.CPUSystem }, formatPercent)
		writeSummary("CPUSoftIRQ", func(s Sample) float64 { return s.CPUSoftIRQ }, formatPercent)
		writeSummary("CPUSteal", func(s Sample) float64 { return s.CPUSteal }, formatPercent)
		writeSummary("MemDirty", func(s Sample) float64 { return s.MemDirtyBytes }, formatBytes)
		writeSummary("MemWriteback", func(s Sample) float64 { return s.MemWritebackBytes }, formatBytes)
		writeSummary("MemCached", func(s Sample) float64 { return s.MemCachedBytes }, formatBytes)
		writeSummary("TCPRetrans", func(s Sample) float64 { return s.TCPRetransPerSec }, formatPerSecond)
		writeSummary("TCPRetransPercent", func(s Sample) float64 { return s.TCPRetransPercent }, formatPercent)
		writeSummary("TCPListenOverflows", func(s Sample) float64 { return s.TCPListenOverflowsPerSec }, formatPerSecond)
		writeSummary("DiskQueueMax", func(s Sample) float64 { return s.DiskQueueMax }, formatCount)
		writeSummary("Entropy", func(s Sample) float64 { return s.EntropyBits }, formatEntropy)
		writeSummary("Zombies", func(s Sample) float64 { return s.ZombieProcesses }, formatCount)
		writeSummary("DState", func(s Sample) float64 { return s.DStateProcesses }, formatCount)
	}

	if len(snapshot.PerCore) > 0 {
		b.WriteString("\n=== CPU cores (latest) ===\n")
		for _, core := range snapshot.PerCore {
			fmt.Fprintf(&b, "%s: %s (iowait %s)\n", core.Name, formatPercent(core.CPU), formatPercent(core.IOWait))
		}
	}
	if len(snapshot.Disks) > 0 {
		b.WriteString("\n=== Filesystems (latest) ===\n")
		for _, disk := range snapshot.Disks {
			fmt.Fprintf(&b, "%s: %s (%s / %s)\n", disk.Mount, formatPercent(disk.Percent), formatBytes(disk.UsedBytes), formatBytes(disk.TotalBytes))
		}
	}
	if snapshot.Current != nil && len(snapshot.Current.Inodes) > 0 {
		b.WriteString("\n=== Inode usage (latest) ===\n")
		for _, inode := range snapshot.Current.Inodes {
			fmt.Fprintf(&b, "%s: %s (%.0f / %.0f)\n", inode.Mount, formatPercent(inode.Percent), inode.Used, inode.Total)
		}
	}
	if snapshot.Current != nil && len(snapshot.Current.DiskIO) > 0 {
		b.WriteString("\n=== Disk iostat (latest) ===\n")
		for _, disk := range snapshot.Current.DiskIO {
			fmt.Fprintf(&b, "%s: await %.1f ms (r %.1f / w %.1f), r/s %.1f, w/s %.1f, %%util %.0f, queue %.0f, read %s, write %s\n",
				disk.Device, disk.AwaitMs, disk.ReadAwaitMs, disk.WriteAwaitMs, disk.ReadIOPS, disk.WriteIOPS, disk.Util, disk.QueueDepth,
				formatRate(disk.ReadBytesPerSec), formatRate(disk.WriteBytesPerSec))
		}
	}
	if len(snapshot.Users) > 0 {
		b.WriteString("\n=== Active users (latest) ===\n")
		for _, user := range snapshot.Users {
			from := user.From
			if from == "" {
				from = "local"
			}
			fmt.Fprintf(&b, "%s %s since %s from %s\n", user.Name, user.TTY, user.LoginAt, from)
		}
	}
	if len(snapshot.Interfaces) > 0 {
		b.WriteString("\n=== Interfaces (latest) ===\n")
		for _, iface := range snapshot.Interfaces {
			fmt.Fprintf(&b, "%s: rx %s, tx %s, errors %.1f/s, drops %.1f/s\n", iface.Name, formatRate(iface.Rx), formatRate(iface.Tx), iface.Errors, iface.Drops)
		}
	}
	if len(snapshot.Processes) > 0 {
		b.WriteString("\n=== Processes (snapshot) ===\n")
		b.WriteString("PID\tPPID\tUSER\tCPU%\tMEM%\tRSS KB\tSTATE\tELAPSED\tCOMMAND\n")
		for _, process := range snapshot.Processes {
			fmt.Fprintf(&b, "%d\t%d\t%s\t%.1f\t%.1f\t%d\t%s\t%s\t%s\n",
				process.PID, process.PPID, process.User, process.CPU, process.Memory, process.RSSKB,
				process.State, process.Elapsed, process.Command)
		}
	}
	if len(snapshot.PerCoreProcesses) > 0 {
		b.WriteString("\n=== Processes by CPU core (snapshot) ===\n")
		for _, group := range snapshot.PerCoreProcesses {
			name := group.Name
			if name == "" {
				name = fmt.Sprintf("cpu%d", group.Core)
			}
			fmt.Fprintf(&b, "%s: %d process(es)\n", name, len(group.Processes))
			for _, process := range group.Processes {
				fmt.Fprintf(&b, "  PID %d\tcpu %.1f%%\tmem %.1f%%\t%s\n",
					process.PID, process.CPU, process.Memory, process.Name)
			}
		}
	}
	if len(snapshot.ServiceLogs) > 0 {
		b.WriteString("\n=== Service logs (tail) ===\n")
		b.WriteString(strings.Join(snapshot.ServiceLogs, "\n"))
		b.WriteString("\n")
	}
	if len(snapshot.ToolOutput) > 0 {
		b.WriteString("\n=== Tool output (tail) ===\n")
		b.WriteString(strings.Join(snapshot.ToolOutput, "\n"))
		b.WriteString("\n")
	}
	return b.String()
}

type chartSpec struct {
	Title       string
	Unit        string
	Color       string
	SeriesCount int
	Series      func(Sample) [4]float64
	Warn        float64
	Crit        float64
	Max         float64
	// DiskDevice marks a per-device disk chart; empty for aggregate charts.
	DiskDevice string
}

func renderHTMLSnapshot(snapshot Snapshot) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"ru\"><head><meta charset=\"utf-8\">")
	fmt.Fprintf(&b, "<title>Elka Monitoring — %s</title>", html.EscapeString(snapshot.Host))
	b.WriteString(`<style>
body{margin:0;background:#09090b;color:#fafafa;font-family:system-ui,-apple-system,"Segoe UI",sans-serif;padding:24px}
h1{font-size:22px;margin:0 0 4px}h2{font-size:15px;margin:28px 0 10px}
.meta{color:#a1a1aa;font-size:12px;margin-bottom:18px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(420px,1fr));gap:16px}
.card{background:#18181b;border:1px solid #3f3f46;border-radius:10px;padding:12px 14px}
.card h3{margin:0 0 6px;font-size:13px;font-weight:600;color:#e4e4e7}
.legend{display:flex;flex-wrap:wrap;gap:4px 14px;margin:0 0 8px;font-size:12px;color:#e4e4e7}
.legend-item{display:inline-flex;align-items:center;gap:6px}
.legend-dot{width:9px;height:9px;border-radius:999px;display:inline-block;flex:none}
.chart svg{width:100%;height:auto;display:block}
table{border-collapse:collapse;width:100%;font-size:12px}
th,td{padding:5px 8px;border-bottom:1px solid #27272a;text-align:left}
th{color:#a1a1aa;font-weight:500}
pre{background:#18181b;border:1px solid #3f3f46;border-radius:10px;padding:12px;overflow:auto;font-size:11px;line-height:1.45;max-height:420px}
.badge{display:inline-block;padding:1px 7px;border-radius:999px;font-size:11px;margin-left:8px}
.warn{background:#78350f;color:#fde68a}.crit{background:#7f1d1d;color:#fecaca}.ok{background:#14532d;color:#bbf7d0}
</style></head><body>`)
	fmt.Fprintf(&b, "<h1>Elka Monitoring — %s</h1>", html.EscapeString(snapshot.Host))
	rangeMeta := ""
	if snapshot.Range != "" {
		rangeMeta = " · диапазон: " + html.EscapeString(snapshot.Range)
	}
	fmt.Fprintf(&b, "<div class=\"meta\">Снимок: %s%s · выборок: %d / %d · буфер логов: %d строк</div>", html.EscapeString(snapshot.GeneratedAt), rangeMeta, snapshot.SampleCount, snapshot.BufferLimit, snapshot.LogBufferLimit)

	thresholds := snapshot.Thresholds
	specs := chartSpecs(thresholds)
	currentSample := Sample{}
	if snapshot.Current != nil {
		currentSample = *snapshot.Current
	}
	specs = append(specs, diskChartSpecs(snapshot.History, currentSample, snapshot.Current != nil, thresholds)...)
	b.WriteString("<div class=\"grid\">")
	for _, spec := range specs {
		fmt.Fprintf(&b, "<div class=\"card\"><h3>%s%s</h3>", html.EscapeString(spec.Title), thresholdBadge(spec))
		b.WriteString(renderHTMLLegend(spec, currentSample, snapshot.Current != nil))
		b.WriteString("<div class=\"chart\">")
		b.WriteString(renderSVGChart(spec, snapshot.History, snapshot.SampleInterval, snapshot.Current != nil && snapshot.Current.Cores > 0 && spec.Title == "Load average", snapshot.Current))
		b.WriteString("</div></div>")
	}
	b.WriteString("</div>")

	if snapshot.Current != nil {
		s := snapshot.Current
		b.WriteString("<h2>Текущие значения</h2><table><tr><th>Метрика</th><th>Значение</th></tr>")
		rows := [][2]string{
			{"CPU", formatPercent(s.CPU)},
			{"IOWait", formatPercent(s.IOWait)},
			{"Load average", fmt.Sprintf("%s / %s / %s", formatLoad(s.Load1), formatLoad(s.Load5), formatLoad(s.Load15))},
			{"RAM", fmt.Sprintf("%s из %s", formatPercent(s.Memory), formatBytes(s.MemTotalBytes))},
			{"Swap", fmt.Sprintf("%s из %s", formatPercent(s.Swap), formatBytes(s.SwapTotalBytes))},
			{"Disk (/)", formatPercent(s.Disk)},
			{"Network", fmt.Sprintf("in %s, out %s", formatRate(s.NetworkIn), formatRate(s.NetworkOut))},
			{"Network errors / drops", fmt.Sprintf("%.1f / %.1f в с", s.NetworkErrors, s.NetworkDrops)},
			{"TCP-соединения", fmt.Sprintf("%.0f", s.TCPConnections)},
			{"Открытые файлы", fmt.Sprintf("%.0f", s.OpenFiles)},
			{"Disk await", fmt.Sprintf("макс %.1f мс / сред. %.1f мс", s.DiskAwaitMax, s.DiskAwaitAvg)},
			{"Disk throughput", fmt.Sprintf("чтение %s, запись %s", formatRate(s.DiskReadBps), formatRate(s.DiskWriteBps))},
			{"Disk IOPS", fmt.Sprintf("чтение %.1f, запись %.1f", s.DiskReadIOPS, s.DiskWriteIOPS)},
			{"Disk queue", fmt.Sprintf("макс %s / всего %s", formatCount(s.DiskQueueMax), formatCount(s.DiskQueueTotal))},
			{"CPU system / softirq / steal", fmt.Sprintf("%s / %s / %s", formatPercent(s.CPUSystem), formatPercent(s.CPUSoftIRQ), formatPercent(s.CPUSteal))},
			{"PSI CPU / RAM / IO (avg10)", fmt.Sprintf("%s / %s / %s", formatPercent(s.PSICPU), formatPercent(s.PSIMemory), formatPercent(s.PSIIO))},
			{"RAM Dirty / Writeback", fmt.Sprintf("%s / %s", formatBytes(s.MemDirtyBytes), formatBytes(s.MemWritebackBytes))},
			{"RAM Cached / Slab / PageTables", fmt.Sprintf("%s / %s / %s", formatBytes(s.MemCachedBytes), formatBytes(s.MemSlabBytes), formatBytes(s.MemPageTablesBytes))},
			{"TCP retrans", fmt.Sprintf("%s (%s)", formatPerSecond(s.TCPRetransPerSec), formatPercent(s.TCPRetransPercent))},
			{"TCP listen overflows / drops", fmt.Sprintf("%s / %s", formatPerSecond(s.TCPListenOverflowsPerSec), formatPerSecond(s.TCPListenDropsPerSec))},
			{"TCP established", formatCount(s.TCPEstablished)},
			{"Entropy / zombies / D-state", fmt.Sprintf("%s / %s / %s", formatEntropy(s.EntropyBits), formatCount(s.ZombieProcesses), formatCount(s.DStateProcesses))},
			{"Processes", fmt.Sprintf("%.0f / %.0f", s.ProcessesRunning, s.ProcessesTotal)},
			{"Uptime", formatUptime(s.Uptime)},
		}
		for _, row := range rows {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td></tr>", html.EscapeString(row[0]), html.EscapeString(row[1]))
		}
		b.WriteString("</table>")
	}
	if len(snapshot.PerCore) > 0 {
		b.WriteString("<h2>Ядра CPU</h2><table><tr><th>Ядро</th><th>Загрузка</th><th>IOWait</th></tr>")
		for _, core := range snapshot.PerCore {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td></tr>", html.EscapeString(core.Name), formatPercent(core.CPU), formatPercent(core.IOWait))
		}
		b.WriteString("</table>")
	}
	if len(snapshot.Disks) > 0 {
		b.WriteString("<h2>Файловые системы</h2><table><tr><th>Точка монтирования</th><th>Занято</th><th>Использовано</th><th>Всего</th></tr>")
		for _, disk := range snapshot.Disks {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>", html.EscapeString(disk.Mount), formatPercent(disk.Percent), formatBytes(disk.UsedBytes), formatBytes(disk.TotalBytes))
		}
		b.WriteString("</table>")
	}
	if snapshot.Current != nil && len(snapshot.Current.Inodes) > 0 {
		b.WriteString("<h2>Использование inode</h2><table><tr><th>Точка монтирования</th><th>Занято</th><th>Всего</th><th>Использовано</th></tr>")
		for _, inode := range snapshot.Current.Inodes {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%.0f</td><td>%.0f</td><td>%s</td></tr>", html.EscapeString(inode.Mount), inode.Used, inode.Total, formatPercent(inode.Percent))
		}
		b.WriteString("</table>")
	}
	if snapshot.Current != nil && len(snapshot.Current.DiskIO) > 0 {
		b.WriteString("<h2>Диски · iostat</h2><table><tr><th>Устройство</th><th>r/s</th><th>w/s</th><th>await</th><th>r_await</th><th>w_await</th><th>%util</th><th>очередь</th><th>Чтение</th><th>Запись</th></tr>")
		for _, disk := range snapshot.Current.DiskIO {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%.1f</td><td>%.1f</td><td>%.1f</td><td>%.1f</td><td>%.1f</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(disk.Device), disk.ReadIOPS, disk.WriteIOPS, disk.AwaitMs, disk.ReadAwaitMs, disk.WriteAwaitMs,
				formatPercent(disk.Util), formatCount(disk.QueueDepth), formatRate(disk.ReadBytesPerSec), formatRate(disk.WriteBytesPerSec))
		}
		b.WriteString("</table>")
	}
	if len(snapshot.Interfaces) > 0 {
		b.WriteString("<h2>Сетевые интерфейсы</h2><table><tr><th>Интерфейс</th><th>Входящий</th><th>Исходящий</th><th>Ошибки / потери</th></tr>")
		for _, iface := range snapshot.Interfaces {
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%.1f / %.1f в с</td></tr>",
				html.EscapeString(iface.Name), formatRate(iface.Rx), formatRate(iface.Tx), iface.Errors, iface.Drops)
		}
		b.WriteString("</table>")
	}
	if len(snapshot.Users) > 0 {
		b.WriteString("<h2>Пользователи на сервере</h2><table><tr><th>Пользователь</th><th>Терминал</th><th>Вход</th><th>Откуда</th></tr>")
		for _, user := range snapshot.Users {
			from := user.From
			if from == "" {
				from = "локально"
			}
			fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				html.EscapeString(user.Name), html.EscapeString(user.TTY), html.EscapeString(user.LoginAt), html.EscapeString(from))
		}
		b.WriteString("</table>")
	}
	if len(snapshot.Processes) > 0 {
		b.WriteString("<h2>Процессы (все)</h2><table><tr><th>PID</th><th>PPID</th><th>Пользователь</th><th>CPU %</th><th>MEM %</th><th>RSS</th><th>Состояние</th><th>Время</th><th>Команда</th></tr>")
		for _, process := range snapshot.Processes {
			fmt.Fprintf(&b, "<tr><td>%d</td><td>%d</td><td>%s</td><td>%.1f</td><td>%.1f</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>",
				process.PID, process.PPID, html.EscapeString(process.User), process.CPU, process.Memory,
				html.EscapeString(formatBytes(float64(process.RSSKB)*1024)), html.EscapeString(process.State),
				html.EscapeString(process.Elapsed), html.EscapeString(process.Command))
		}
		b.WriteString("</table>")
	}
	if len(snapshot.PerCoreProcesses) > 0 {
		b.WriteString("<h2>Процессы по ядрам CPU</h2><table><tr><th>Ядро</th><th>PID</th><th>CPU %</th><th>MEM %</th><th>Команда</th></tr>")
		for _, group := range snapshot.PerCoreProcesses {
			name := group.Name
			if name == "" {
				name = fmt.Sprintf("cpu%d", group.Core)
			}
			if len(group.Processes) == 0 {
				fmt.Fprintf(&b, "<tr><td>%s</td><td>—</td><td>—</td><td>—</td><td>нет процессов</td></tr>", html.EscapeString(name))
				continue
			}
			for _, process := range group.Processes {
				fmt.Fprintf(&b, "<tr><td>%s</td><td>%d</td><td>%.1f</td><td>%.1f</td><td>%s</td></tr>",
					html.EscapeString(name), process.PID, process.CPU, process.Memory, html.EscapeString(process.Name))
			}
		}
		b.WriteString("</table>")
	}
	if len(snapshot.ServiceLogs) > 0 {
		b.WriteString("<h2>Логи сервисов (хвост)</h2><pre>")
		b.WriteString(html.EscapeString(strings.Join(snapshot.ServiceLogs, "\n")))
		b.WriteString("</pre>")
	}
	if len(snapshot.ToolOutput) > 0 {
		b.WriteString("<h2>Вывод инструментов (хвост)</h2><pre>")
		b.WriteString(html.EscapeString(strings.Join(snapshot.ToolOutput, "\n")))
		b.WriteString("</pre>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func colorHex(value color.NRGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", value.R, value.G, value.B)
}

// renderHTMLLegend mirrors the in-app chart legend: colored dot, series name and, when a current
// sample is available, its latest value. The fixed dark palette matches the snapshot SVG lines.
func renderHTMLLegend(spec chartSpec, sample Sample, hasCurrent bool) string {
	items := chartLegendWithColors(spec, sample, hasCurrent, darkSeriesColors(spec))
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<div class=\"legend\">")
	for _, item := range items {
		fmt.Fprintf(&b, "<span class=\"legend-item\"><span class=\"legend-dot\" style=\"background:%s\"></span>%s</span>",
			colorHex(item.Color), html.EscapeString(item.Label))
	}
	b.WriteString("</div>")
	return b.String()
}

func thresholdBadge(spec chartSpec) string {
	if spec.Warn <= 0 && spec.Crit <= 0 {
		return ""
	}
	return fmt.Sprintf("<span class=\"meta\"> · порог %.0f / %.0f %s</span>", spec.Warn, spec.Crit, html.EscapeString(spec.Unit))
}

func renderSVGChart(spec chartSpec, history []Sample, sampleIntervalSeconds int, loadPerCore bool, current *Sample) string {
	const width, height = 640, 210
	const paddingLeft, paddingRight, paddingTop, paddingBottom = 54, 12, 18, 26
	plotW := width - paddingLeft - paddingRight
	plotH := height - paddingTop - paddingBottom
	var b strings.Builder
	fmt.Fprintf(&b, "<svg viewBox=\"0 0 %d %d\" role=\"img\" aria-label=\"%s\">", width, height, html.EscapeString(spec.Title))
	b.WriteString(`<rect width="100%" height="100%" fill="#18181b"/>`)
	// Determine max value.
	cores := 1.0
	if loadPerCore && current != nil && current.Cores > 0 {
		cores = float64(current.Cores)
	}
	maxValue := spec.Max
	if maxValue <= 0 {
		for _, sample := range history {
			values := spec.Series(sample)
			for index := 0; index < spec.SeriesCount; index++ {
				if values[index] > maxValue {
					maxValue = values[index]
				}
			}
		}
		if maxValue <= 0 {
			maxValue = 1
		}
		if spec.Warn > 0 && maxValue < spec.Warn*cores*1.25 {
			maxValue = spec.Warn * cores * 1.25
		}
		if spec.Crit > 0 && maxValue < spec.Crit*cores*1.25 {
			maxValue = spec.Crit * cores * 1.25
		}
		maxValue *= 1.1
	}
	xAt := func(index, count int) float64 {
		if count <= 1 {
			return float64(paddingLeft)
		}
		return float64(paddingLeft) + float64(index)*float64(plotW)/float64(count-1)
	}
	yAt := func(value float64) float64 {
		if value < 0 {
			return float64(paddingTop + plotH)
		}
		return float64(paddingTop+plotH) - math.Min(value/maxValue, 1.05)*float64(plotH)
	}
	// Grid + y labels + axis captions.
	fmt.Fprintf(&b, `<text x="2" y="11" fill="#a1a1aa" font-size="9">%s</text>`, html.EscapeString(chartAxisCaption(spec)))
	fmt.Fprintf(&b, `<text x="%d" y="11" fill="#a1a1aa" font-size="9" text-anchor="end">время</text>`, width-paddingRight)
	for i := 0; i <= 4; i++ {
		y := float64(paddingTop) + float64(plotH)*float64(i)/4
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#27272a" stroke-width="1"/>`, paddingLeft, y, width-paddingRight, y)
		value := maxValue * (1 - float64(i)/4)
		fmt.Fprintf(&b, `<text x="%d" y="%.1f" fill="#71717a" font-size="9" text-anchor="end">%s</text>`, paddingLeft-6, y+3, html.EscapeString(svgAxisValue(value, spec.Unit)))
	}
	if len(history) > 0 {
		startTs := history[0].Timestamp
		endTs := history[len(history)-1].Timestamp
		span := time.Duration(endTs-startTs) * time.Millisecond
		timeLayout := "15:04:05"
		if span > 15*time.Minute {
			timeLayout = "15:04"
		}
		for i := 0; i <= 3; i++ {
			ts := startTs
			if endTs > startTs {
				ts = startTs + int64(float64(endTs-startTs)*float64(i)/3)
			}
			x := float64(paddingLeft) + float64(plotW)*float64(i)/3
			anchor := "middle"
			if i == 0 {
				anchor = "start"
			} else if i == 3 {
				anchor = "end"
			}
			fmt.Fprintf(&b, `<text x="%.1f" y="%d" fill="#71717a" font-size="9" text-anchor="%s">%s</text>`, x, height-8, anchor, time.UnixMilli(ts).Format(timeLayout))
		}
	}
	// Threshold lines.
	if spec.Warn > 0 {
		y := yAt(spec.Warn * cores)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#f59e0b" stroke-width="1" stroke-dasharray="5 4" opacity="0.9"/>`, paddingLeft, y, width-paddingRight, y)
	}
	if spec.Crit > 0 {
		y := yAt(spec.Crit * cores)
		fmt.Fprintf(&b, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#ef4444" stroke-width="1" stroke-dasharray="5 4" opacity="0.9"/>`, paddingLeft, y, width-paddingRight, y)
	}
	// Downsample to keep snapshot SVG compact.
	maxPoints := 600
	step := 1
	if len(history) > maxPoints {
		step = int(math.Ceil(float64(len(history)) / float64(maxPoints)))
	}
	filtered := history
	if step > 1 {
		filtered = make([]Sample, 0, len(history)/step+1)
		for i := 0; i < len(history); i += step {
			filtered = append(filtered, history[i])
		}
		if len(history) > 0 && (len(history)-1)%step != 0 {
			filtered = append(filtered, history[len(history)-1])
		}
	}
	colors := darkSeriesColors(spec)
	seriesCount := spec.SeriesCount
	gapBase := inferChartGapThresholdMs(history)
	if sampleIntervalSeconds > 0 {
		gapBase = chartGapThresholdMs(sampleIntervalSeconds)
	}
	gapMs := gapBase * int64(step)
	for series := 0; series < seriesCount; series++ {
		color := colorHex(colors[series%len(colors)])
		var path strings.Builder
		started := false
		var previousTimestamp int64
		hasPrevious := false
		for index, sample := range filtered {
			if gapMs > 0 && hasPrevious && sample.Timestamp-previousTimestamp > gapMs {
				started = false
			}
			previousTimestamp = sample.Timestamp
			hasPrevious = true
			value := spec.Series(sample)[series]
			if value < 0 {
				started = false
				continue
			}
			x := xAt(index, len(filtered))
			y := yAt(value)
			if !started {
				fmt.Fprintf(&path, "M%.1f %.1f", x, y)
				started = true
			} else {
				fmt.Fprintf(&path, " L%.1f %.1f", x, y)
			}
		}
		if started {
			fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="1.5" stroke-linejoin="round" stroke-linecap="round"/>`, path.String(), color)
		}
	}
	b.WriteString("</svg>")
	return b.String()
}

func ifTrue(condition bool, whenTrue, whenFalse float64) float64 {
	if condition {
		return whenTrue
	}
	return whenFalse
}

func svgAxisValue(value float64, unit string) string {
	if unit == "B/s" {
		return formatBytes(value)
	}
	if unit == "%" {
		return fmt.Sprintf("%.0f%%", value)
	}
	if unit == "ms" {
		if value >= 10 {
			return fmt.Sprintf("%.0f", value)
		}
		return fmt.Sprintf("%.1f", value)
	}
	if unit == "B" {
		return formatBytes(value)
	}
	if unit == "IO" {
		return fmt.Sprintf("%.0f", value)
	}
	if value >= 10 {
		return fmt.Sprintf("%.0f", value)
	}
	return fmt.Sprintf("%.2f", value)
}
