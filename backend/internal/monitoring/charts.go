package monitoring

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func chartSpecs(c Thresholds) []chartSpec {
	return []chartSpec{
		{Title: "CPU", Unit: "%", Color: "#38bdf8", Warn: c.CPUWarn, Crit: c.CPUCrit, Max: 100, SeriesCount: 1, Series: func(s Sample) [4]float64 { return [4]float64{s.CPU} }},
		{Title: "Memory / Swap", Unit: "%", Color: "#34d399", Warn: c.RAMWarn, Crit: c.RAMCrit, Max: 100, SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.Memory, s.Swap} }},
		{Title: "Load average", Unit: "", Color: "#a78bfa", Warn: c.LoadPerCoreWarn, Crit: c.LoadPerCoreCrit, SeriesCount: 3, Series: func(s Sample) [4]float64 { return [4]float64{s.Load1, s.Load5, s.Load15} }},
		{Title: "IOWait", Unit: "%", Color: "#fb923c", Warn: c.IOWaitWarn, Crit: c.IOWaitCrit, Max: 100, SeriesCount: 1, Series: func(s Sample) [4]float64 { return [4]float64{s.IOWait} }},
		{Title: "Network", Unit: "B/s", Color: "#60a5fa", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.NetworkIn, s.NetworkOut} }},
		{Title: "Disk await", Unit: "ms", Color: "#fbbf24", Warn: c.DiskAwaitWarn, Crit: c.DiskAwaitCrit, SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.DiskAwaitMax, s.DiskAwaitAvg} }},
		{Title: "Disk throughput", Unit: "B/s", Color: "#34d399", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.DiskReadBps, s.DiskWriteBps} }},
		{Title: "Disk IOPS", Unit: "ops/s", Color: "#f472b6", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.DiskReadIOPS, s.DiskWriteIOPS} }},
		{Title: "Network errors / drops", Unit: "/s", Color: "#f87171", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.NetworkErrors, s.NetworkDrops} }},
		{Title: "PSI pressure", Unit: "%", Color: "#fb7185", Max: 100, SeriesCount: 3, Series: func(s Sample) [4]float64 { return [4]float64{s.PSICPU, s.PSIMemory, s.PSIIO} }},
		{Title: "CPU system / softirq / steal", Unit: "%", Color: "#818cf8", Max: 100, SeriesCount: 3, Series: func(s Sample) [4]float64 { return [4]float64{s.CPUSystem, s.CPUSoftIRQ, s.CPUSteal} }},
		{Title: "Disk queue", Unit: "IO", Color: "#2dd4bf", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.DiskQueueMax, s.DiskQueueTotal} }},
		{Title: "TCP retransmits / overflows", Unit: "/s", Color: "#f97316", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.TCPRetransPerSec, s.TCPListenOverflowsPerSec} }},
		{Title: "Memory dirty / writeback", Unit: "B", Color: "#e879f9", SeriesCount: 2, Series: func(s Sample) [4]float64 { return [4]float64{s.MemDirtyBytes, s.MemWritebackBytes} }},
	}
}
func diskMetricByDevice(sample Sample, device string) (DiskIOMetric, bool) {
	for _, disk := range sample.DiskIO {
		if disk.Device == device {
			return disk, true
		}
	}
	return DiskIOMetric{}, false
}

func diskChartSpec(device string, c Thresholds) chartSpec {
	return chartSpec{
		Title:       "Disk await · " + device,
		Unit:        "ms",
		Color:       "#fbbf24",
		Warn:        c.DiskAwaitWarn,
		Crit:        c.DiskAwaitCrit,
		SeriesCount: 3,
		DiskDevice:  device,
		Series: func(s Sample) [4]float64 {
			metric, ok := diskMetricByDevice(s, device)
			if !ok {
				return [4]float64{-1, -1, -1, -1}
			}
			return [4]float64{metric.AwaitMs, metric.ReadAwaitMs, metric.WriteAwaitMs}
		},
	}
}

func diskChartSpecs(history []Sample, current Sample, hasCurrent bool, c Thresholds) []chartSpec {
	seen := make(map[string]bool)
	if hasCurrent {
		for _, disk := range current.DiskIO {
			seen[disk.Device] = true
		}
	}
	for _, sample := range history {
		for _, disk := range sample.DiskIO {
			seen[disk.Device] = true
		}
	}
	devices := make([]string, 0, len(seen))
	for device := range seen {
		devices = append(devices, device)
	}
	sort.Strings(devices)
	specs := make([]chartSpec, 0, len(devices))
	for _, device := range devices {
		specs = append(specs, diskChartSpec(device, c))
	}
	return specs
}

func chartValueText(spec chartSpec, sample Sample) string {
	if spec.DiskDevice != "" {
		metric, ok := diskMetricByDevice(sample, spec.DiskDevice)
		if !ok {
			return "—"
		}
		return fmt.Sprintf("%.2f мс", metric.AwaitMs)
	}
	switch spec.Title {
	case "CPU":
		return formatPercent(sample.CPU)
	case "IOWait":
		return formatPercent(sample.IOWait)
	case "Load average":
		return fmt.Sprintf("%s / %s / %s", formatLoad(sample.Load1), formatLoad(sample.Load5), formatLoad(sample.Load15))
	case "Memory / Swap":
		return formatPercent(sample.Memory)
	case "Disk (/)":
		return formatPercent(sample.Disk)
	case "Network":
		return fmt.Sprintf("↓ %s · ↑ %s", formatRate(sample.NetworkIn), formatRate(sample.NetworkOut))
	case "Disk await":
		if sample.DiskAwaitMax < 0 {
			return "—"
		}
		return fmt.Sprintf("макс %.1f мс · среднее по дискам %.1f мс", sample.DiskAwaitMax, sample.DiskAwaitAvg)
	case "Disk throughput":
		if sample.DiskReadBps < 0 {
			return "—"
		}
		return fmt.Sprintf("чтение %s · запись %s", formatRate(sample.DiskReadBps), formatRate(sample.DiskWriteBps))
	case "Disk IOPS":
		if sample.DiskReadIOPS < 0 {
			return "—"
		}
		return fmt.Sprintf("чтение %.1f · запись %.1f оп/с", sample.DiskReadIOPS, sample.DiskWriteIOPS)
	case "Network errors / drops":
		if sample.NetworkErrors < 0 {
			return "—"
		}
		return fmt.Sprintf("ошибки %.1f/с · потери %.1f/с", sample.NetworkErrors, sample.NetworkDrops)
	case "PSI pressure":
		if sample.PSICPU < 0 && sample.PSIMemory < 0 && sample.PSIIO < 0 {
			return "—"
		}
		return fmt.Sprintf("CPU %s · RAM %s · IO %s", formatPercent(sample.PSICPU), formatPercent(sample.PSIMemory), formatPercent(sample.PSIIO))
	case "CPU system / softirq / steal":
		if sample.CPUSystem < 0 && sample.CPUSoftIRQ < 0 && sample.CPUSteal < 0 {
			return "—"
		}
		return fmt.Sprintf("system %s · softirq %s · steal %s", formatPercent(sample.CPUSystem), formatPercent(sample.CPUSoftIRQ), formatPercent(sample.CPUSteal))
	case "Disk queue":
		if sample.DiskQueueMax < 0 {
			return "—"
		}
		return fmt.Sprintf("макс %s · всего %s", formatCount(sample.DiskQueueMax), formatCount(sample.DiskQueueTotal))
	case "TCP retransmits / overflows":
		if sample.TCPRetransPerSec < 0 {
			return "—"
		}
		return fmt.Sprintf("retrans %s · overflows %s", formatPerSecond(sample.TCPRetransPerSec), formatPerSecond(sample.TCPListenOverflowsPerSec))
	case "Memory dirty / writeback":
		if sample.MemDirtyBytes < 0 {
			return "—"
		}
		return fmt.Sprintf("dirty %s · writeback %s", formatBytes(sample.MemDirtyBytes), formatBytes(sample.MemWritebackBytes))
	default:
		return ""
	}
}

func chartSubtitle(spec chartSpec, sample Sample, cores int, thresholds Thresholds) string {
	if spec.DiskDevice != "" {
		return fmt.Sprintf("Устройство %s · await / r_await / w_await · порог %.1f / %.1f мс", spec.DiskDevice, spec.Warn, spec.Crit)
	}
	switch spec.Title {
	case "CPU":
		return fmt.Sprintf("Загрузка всех ядер · порог %.0f%% / %.0f%%", spec.Warn, spec.Crit)
	case "IOWait":
		return fmt.Sprintf("Ожидание дисковых операций · порог %.0f%% / %.0f%%", spec.Warn, spec.Crit)
	case "Load average":
		return fmt.Sprintf("Порог %.2f / %.2f на ядро (%.1f / %.1f при %d ядрах)", spec.Warn, spec.Crit, spec.Warn*float64(cores), spec.Crit*float64(cores), cores)
	case "Memory / Swap":
		free := sample.MemTotalBytes - sample.MemTotalBytes*sample.Memory/100
		return fmt.Sprintf("Свободно %s из %s · порог RAM %.0f%% / %.0f%%", formatBytes(free), formatBytes(sample.MemTotalBytes), spec.Warn, spec.Crit)
	case "Disk (/)":
		return fmt.Sprintf("Занятость корневого раздела / · порог %.0f%% / %.0f%%", spec.Warn, spec.Crit)
	case "Network":
		return fmt.Sprintf("Трафик по всем интерфейсам, кроме lo · ошибки %s/с, потери %s/с", fmt.Sprintf("%.0f", sample.NetworkErrors), fmt.Sprintf("%.0f", sample.NetworkDrops))
	case "Disk await":
		return fmt.Sprintf("Задержка дисков (iostat await) · порог %.1f / %.1f мс · %d устройств", spec.Warn, spec.Crit, len(sample.DiskIO))
	case "Disk throughput":
		return "Суммарные чтение и запись по дискам"
	case "Disk IOPS":
		return "Суммарные операции чтения и записи в секунду (iostat r/s, w/s)"
	case "Network errors / drops":
		return "Ошибки и потери пакетов по всем интерфейсам, кроме lo"
	case "PSI pressure":
		return "Pressure Stall Information · some avg10: ожидание CPU, памяти и диска"
	case "CPU system / softirq / steal":
		return "Детализация /proc/stat: system, softirq и steal"
	case "Disk queue":
		return fmt.Sprintf("Текущая очередь I/O по дискам · макс %s · всего %s", formatCount(sample.DiskQueueMax), formatCount(sample.DiskQueueTotal))
	case "TCP retransmits / overflows":
		return fmt.Sprintf("TCP retransmits %s · listen overflows %s · drops %s", formatPerSecond(sample.TCPRetransPerSec), formatPerSecond(sample.TCPListenOverflowsPerSec), formatPerSecond(sample.TCPListenDropsPerSec))
	case "Memory dirty / writeback":
		return "Несохранённые и записываемые страницы памяти (/proc/meminfo)"
	default:
		return ""
	}
}

func colorFromHex(value string) color.NRGBA {
	if activeTheme == themeLight {
		if mapped, ok := lightChartColors[strings.ToLower(value)]; ok {
			value = mapped
		}
	}
	var r, g, b uint8
	if _, err := fmt.Sscanf(value, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return colorAccent
	}
	return color.NRGBA{R: r, G: g, B: b, A: 255}
}

func seriesColors(spec chartSpec) []color.NRGBA {
	base := colorFromHex(spec.Color)
	if activeTheme == themeLight {
		return []color.NRGBA{
			base,
			{R: 8, G: 145, B: 178, A: 255},
			{R: 202, G: 138, B: 4, A: 255},
			{R: 219, G: 39, B: 119, A: 255},
		}
	}
	return []color.NRGBA{
		base,
		{R: 34, G: 211, B: 238, A: 255},
		{R: 250, G: 204, B: 21, A: 255},
		{R: 244, G: 114, B: 182, A: 255},
	}
}

type legendItem struct {
	Label string
	Color color.NRGBA
}

func chartLegend(spec chartSpec, sample Sample, hasCurrent bool) []legendItem {
	colors := seriesColors(spec)
	withValue := func(label, value string) string {
		if !hasCurrent {
			return label
		}
		return label + " " + value
	}
	if spec.DiskDevice != "" {
		metric, ok := diskMetricByDevice(sample, spec.DiskDevice)
		value := func(v float64) string {
			if !ok {
				return "—"
			}
			return fmt.Sprintf("%.2f мс", v)
		}
		return []legendItem{
			{Label: withValue("await", value(metric.AwaitMs)), Color: colors[0]},
			{Label: withValue("r_await", value(metric.ReadAwaitMs)), Color: colors[1]},
			{Label: withValue("w_await", value(metric.WriteAwaitMs)), Color: colors[2]},
		}
	}
	switch spec.Title {
	case "Memory / Swap":
		return []legendItem{
			{Label: withValue("RAM", formatPercent(sample.Memory)), Color: colors[0]},
			{Label: withValue("Swap", formatPercent(sample.Swap)), Color: colors[1]},
		}
	case "Load average":
		return []legendItem{
			{Label: withValue("1 мин", formatLoad(sample.Load1)), Color: colors[0]},
			{Label: withValue("5 мин", formatLoad(sample.Load5)), Color: colors[1]},
			{Label: withValue("15 мин", formatLoad(sample.Load15)), Color: colors[2]},
		}
	case "Network":
		return []legendItem{
			{Label: withValue("Входящий", formatRate(sample.NetworkIn)), Color: colors[0]},
			{Label: withValue("Исходящий", formatRate(sample.NetworkOut)), Color: colors[1]},
		}
	case "Disk await":
		return []legendItem{
			{Label: withValue("макс", fmt.Sprintf("%.1f мс", sample.DiskAwaitMax)), Color: colors[0]},
			{Label: withValue("среднее по дискам", fmt.Sprintf("%.1f мс", sample.DiskAwaitAvg)), Color: colors[1]},
		}
	case "Disk throughput":
		return []legendItem{
			{Label: withValue("Чтение", formatRate(sample.DiskReadBps)), Color: colors[0]},
			{Label: withValue("Запись", formatRate(sample.DiskWriteBps)), Color: colors[1]},
		}
	case "Disk IOPS":
		return []legendItem{
			{Label: withValue("Чтение", fmt.Sprintf("%.1f оп/с", sample.DiskReadIOPS)), Color: colors[0]},
			{Label: withValue("Запись", fmt.Sprintf("%.1f оп/с", sample.DiskWriteIOPS)), Color: colors[1]},
		}
	case "Network errors / drops":
		return []legendItem{
			{Label: withValue("Ошибки", fmt.Sprintf("%.1f/с", sample.NetworkErrors)), Color: colors[0]},
			{Label: withValue("Потери", fmt.Sprintf("%.1f/с", sample.NetworkDrops)), Color: colors[1]},
		}
	case "PSI pressure":
		return []legendItem{
			{Label: withValue("CPU", formatPercent(sample.PSICPU)), Color: colors[0]},
			{Label: withValue("Память", formatPercent(sample.PSIMemory)), Color: colors[1]},
			{Label: withValue("Диск", formatPercent(sample.PSIIO)), Color: colors[2]},
		}
	case "CPU system / softirq / steal":
		return []legendItem{
			{Label: withValue("System", formatPercent(sample.CPUSystem)), Color: colors[0]},
			{Label: withValue("SoftIRQ", formatPercent(sample.CPUSoftIRQ)), Color: colors[1]},
			{Label: withValue("Steal", formatPercent(sample.CPUSteal)), Color: colors[2]},
		}
	case "Disk queue":
		return []legendItem{
			{Label: withValue("Макс", formatCount(sample.DiskQueueMax)), Color: colors[0]},
			{Label: withValue("Всего", formatCount(sample.DiskQueueTotal)), Color: colors[1]},
		}
	case "TCP retransmits / overflows":
		return []legendItem{
			{Label: withValue("Retransmits", formatPerSecond(sample.TCPRetransPerSec)), Color: colors[0]},
			{Label: withValue("Listen overflows", formatPerSecond(sample.TCPListenOverflowsPerSec)), Color: colors[1]},
		}
	case "Memory dirty / writeback":
		return []legendItem{
			{Label: withValue("Dirty", formatBytes(sample.MemDirtyBytes)), Color: colors[0]},
			{Label: withValue("Writeback", formatBytes(sample.MemWritebackBytes)), Color: colors[1]},
		}
	default:
		return nil
	}
}

func chartStatus(spec chartSpec, sample Sample, cores int) string {
	value := 0.0
	if spec.DiskDevice != "" {
		metric, ok := diskMetricByDevice(sample, spec.DiskDevice)
		if !ok {
			return ""
		}
		value = metric.AwaitMs
	} else {
		switch spec.Title {
		case "CPU":
			value = sample.CPU
		case "IOWait":
			value = sample.IOWait
		case "Load average":
			value = sample.Load1
			if cores > 0 {
				value = sample.Load1 / float64(cores)
			}
		case "Memory / Swap":
			value = math.Max(sample.Memory, sample.Swap)
		case "Disk (/)":
			value = sample.Disk
		case "Disk await":
			value = sample.DiskAwaitMax
		default:
			return ""
		}
	}
	if value < 0 {
		return ""
	}
	if spec.Crit > 0 && value >= spec.Crit {
		return "crit"
	}
	if spec.Warn > 0 && value >= spec.Warn {
		return "warn"
	}
	return "ok"
}

// ---------------------------------------------------------------------------
// Overview dashboard
// ---------------------------------------------------------------------------

func (m *monitorApp) layoutOverview(gtx layout.Context) layout.Dimensions {
	m.syncChartRangeFromEditor()
	for index, option := range sampleIntervalOptions {
		if m.sampleIntervalClicks[index].Clicked(gtx) {
			m.setSampleInterval(option)
		}
	}
	// Range controls are UI state and never locked with the metrics. There is no Apply button:
	// typing a valid number of minutes updates the graphs immediately.
	rangeBar := func(gtx layout.Context) layout.Dimensions {
		return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Показывать за:", 13, colorMuted)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Dp(unit.Dp(64))
							gtx.Constraints.Max.X = gtx.Constraints.Min.X
							return m.editor(gtx, &m.chartRangeEditor, "5")
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, "минут", 13, colorMuted)
							})
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							status := m.chartRangeStatus
							colorStatus := colorMuted
							if status == "" {
								status = fmt.Sprintf("Окно графика: %s мин · в буфере: %d точек · интервал %d с", formatMinutes(m.chartMinutes), len(m.history), m.sampleInterval)
							} else {
								colorStatus = colorWarn
							}
							label := material.Label(m.theme, 12, status)
							label.Color = colorStatus
							label.Alignment = text.End
							label.MaxLines = 1
							return label.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						children := []layout.FlexChild{
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, "Частота измерений:", 13, colorMuted)
							}),
						}
						for index, option := range sampleIntervalOptions {
							index := index
							option := option
							children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return m.optionButton(gtx, &m.sampleIntervalClicks[index], fmt.Sprintf("%d с", option), m.sampleInterval == option)
								})
							}))
						}
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
					})
				}),
			)
		})
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.lastError != "" && len(m.history) == 0 {
		return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(rangeBar),
				layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, "Нет данных мониторинга", 17, colorFg)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return m.label(gtx, m.lastError, 14, colorCrit)
							}),
						)
					})
				}),
			)
		})
	}

	thresholds := m.thresholds
	windowEnd := time.Now().UnixMilli()
	history, chartWindow := buildChartWindow(m.history, m.chartMinutes, windowEnd)
	current := m.current
	hasCurrent := m.hasCurrent
	cores := 1
	if hasCurrent && current.Cores > 0 {
		cores = current.Cores
	}
	specs := chartSpecs(thresholds)
	byTitle := make(map[string]chartSpec, len(specs))
	for _, spec := range specs {
		byTitle[spec.Title] = spec
	}

	chart := func(title string) layout.Widget {
		spec := byTitle[title]
		return func(gtx layout.Context) layout.Dimensions {
			return m.chartCard(gtx, spec, history, chartWindow, current, hasCurrent, cores, thresholds)
		}
	}
	chartForSpec := func(spec chartSpec) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return m.chartCard(gtx, spec, history, chartWindow, current, hasCurrent, cores, thresholds)
		}
	}

	rows := []layout.Widget{
		// The summary is always the first block on the overview page.
		func(gtx layout.Context) layout.Dimensions {
			return m.factsCard(gtx, current, hasCurrent)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.usersCard(gtx, current, hasCurrent)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("CPU"), chart("Memory / Swap"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("Load average"), chart("IOWait"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("Disk await"), chart("Disk throughput"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.diskIOCard(gtx, current, hasCurrent)
		},
		// Disk space is presented as a table, not as a graph. The network plot takes the full row.
		func(gtx layout.Context) layout.Dimensions {
			return chart("Network")(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("Disk IOPS"), chart("Network errors / drops"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("PSI pressure"), chart("CPU system / softirq / steal"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx, chart("Disk queue"), chart("TCP retransmits / overflows"))
		},
		func(gtx layout.Context) layout.Dimensions {
			return chart("Memory dirty / writeback")(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.extraMetricsCard(gtx, current, hasCurrent)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return m.coresCard(gtx, current, hasCurrent, cores, thresholds, false)
				},
				func(gtx layout.Context) layout.Dimensions { return m.disksCard(gtx, current, hasCurrent, thresholds) },
			)
		},
	}

	// Per-disk latency history cards live right below the aggregate disk charts, above the disk table.
	diskSpecs := diskChartSpecs(history, current, hasCurrent, thresholds)
	if len(diskSpecs) > 0 {
		diskRows := make([]layout.Widget, 0, (len(diskSpecs)+1)/2)
		for index := 0; index < len(diskSpecs); index += 2 {
			leftSpec := diskSpecs[index]
			if index+1 < len(diskSpecs) {
				rightSpec := diskSpecs[index+1]
				diskRows = append(diskRows, func(gtx layout.Context) layout.Dimensions {
					return m.dashboardRow(gtx, chartForSpec(leftSpec), chartForSpec(rightSpec))
				})
			} else {
				diskRows = append(diskRows, chartForSpec(leftSpec))
			}
		}
		const insertAt = 5
		nextRows := make([]layout.Widget, 0, len(rows)+len(diskRows))
		nextRows = append(nextRows, rows[:insertAt]...)
		nextRows = append(nextRows, diskRows...)
		nextRows = append(nextRows, rows[insertAt:]...)
		rows = nextRows
	}

	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, rangeBar)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return m.overviewList.Layout(gtx, len(rows), func(gtx layout.Context, index int) layout.Dimensions {
					return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, rows[index])
				})
			}),
		)
	})
}

type chartWindow struct {
	startMs int64
	endMs   int64
}

// buildChartWindow always keeps the graph scaled to the requested number of minutes, regardless of
// how much time has passed since the window opened. Points keep their real timestamps on that
// fixed time axis; the right edge is "now".
func buildChartWindow(history []Sample, minutes float64, endMs int64) ([]Sample, chartWindow) {
	if minutes <= 0 {
		minutes = 5
	}
	startMs := endMs - int64(minutes*60*1000)
	start := 0
	for start < len(history) && history[start].Timestamp < startMs {
		start++
	}
	return history[start:], chartWindow{startMs: startMs, endMs: endMs}
}

func coreNumber(name string, fallback int) int {
	var number int
	if _, err := fmt.Sscanf(name, "cpu%d", &number); err == nil {
		return number
	}
	return fallback
}

// syncChartRangeFromEditor applies a valid number immediately while the user types. There is no
// Apply button: the range changes as soon as the text is a valid number of minutes.
func (m *monitorApp) syncChartRangeFromEditor() {
	minutes, err := strconv.ParseFloat(strings.TrimSpace(m.chartRangeEditor.Text()), 64)
	if err != nil || math.IsNaN(minutes) || math.IsInf(minutes, 0) || minutes < 1 || minutes > 1440 {
		const message = "Введите число минут от 1 до 1440"
		if m.chartRangeStatus != message {
			m.chartRangeStatus = message
			m.invalidate()
		}
		return
	}
	changed := false
	if minutes != m.chartMinutes {
		m.chartMinutes = minutes
		changed = true
	}
	if m.chartRangeStatus != "" {
		m.chartRangeStatus = ""
		changed = true
	}
	if changed {
		m.invalidate()
	}
}

func formatMinutes(minutes float64) string {
	if minutes == math.Trunc(minutes) {
		return fmt.Sprintf("%.0f", minutes)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", minutes), "0"), ".")
}

func filterHistoryRange(history []Sample, minutes float64) []Sample {
	if len(history) == 0 || minutes <= 0 {
		return history
	}
	visible, _ := buildChartWindow(history, minutes, history[len(history)-1].Timestamp)
	return visible
}

func (m *monitorApp) dashboardRow(gtx layout.Context, left, right layout.Widget) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(10))}.Layout(gtx,
		layout.Flexed(1, left),
		layout.Flexed(1, right),
	)
}

func (m *monitorApp) chartCard(gtx layout.Context, spec chartSpec, history []Sample, window chartWindow, current Sample, hasCurrent bool, cores int, thresholds Thresholds) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, 6)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			valueText := "—"
			valueColor := colorFg
			if hasCurrent {
				valueText = chartValueText(spec, current)
				switch chartStatus(spec, current, cores) {
				case "crit":
					valueColor = colorCrit
				case "warn":
					valueColor = colorWarn
				}
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, spec.Title, 15, colorFg)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, valueText, 19, valueColor)
				}),
			)
		}))
		if legend := chartLegend(spec, current, hasCurrent); len(legend) > 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.legendRow(gtx, legend)
				})
			}))
		}
		if hasCurrent {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				subtitle := chartSubtitle(spec, current, cores, thresholds)
				label := material.Label(m.theme, 12, subtitle)
				label.Color = colorMuted
				label.MaxLines = 2
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
			}))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				height := gtx.Dp(unit.Dp(205))
				gtx.Constraints.Min.Y = height
				gtx.Constraints.Max.Y = height
				return m.drawChart(gtx, spec, history, window, cores)
			})
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) legendRow(gtx layout.Context, items []legendItem) layout.Dimensions {
	children := make([]layout.FlexChild, 0, len(items))
	for _, item := range items {
		item := item
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						size := gtx.Dp(unit.Dp(9))
						gtx.Constraints.Min = image.Pt(size, size)
						gtx.Constraints.Max = image.Pt(size, size)
						paint.FillShape(gtx.Ops, item.Color, clip.UniformRRect(image.Rect(0, 0, size, size), size/2).Op(gtx.Ops))
						return layout.Dimensions{Size: image.Pt(size, size)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 13, item.Label)
							label.Color = colorFg
							label.MaxLines = 1
							return label.Layout(gtx)
						})
					}),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

func chartAxisCaption(spec chartSpec) string {
	if spec.DiskDevice != "" {
		return "await, мс"
	}
	switch spec.Title {
	case "CPU":
		return "CPU, %"
	case "IOWait":
		return "IOWait, %"
	case "Load average":
		return "Load average, LA"
	case "Memory / Swap":
		return "RAM / Swap, %"
	case "Disk (/)":
		return "Диск, %"
	case "Network":
		return "Сеть, Б/с"
	case "Disk await":
		return "Disk await, мс"
	case "Disk throughput":
		return "Диск, Б/с"
	case "Disk IOPS":
		return "Диск, оп/с"
	case "Network errors / drops":
		return "Сеть, /с"
	case "PSI pressure":
		return "PSI, %"
	case "CPU system / softirq / steal":
		return "CPU mode, %"
	case "Disk queue":
		return "Диск, очередь IO"
	case "TCP retransmits / overflows":
		return "TCP, /с"
	case "Memory dirty / writeback":
		return "Память, Б"
	default:
		return spec.Title
	}
}

func formatAxisValue(value float64, unit string) string {
	switch unit {
	case "%":
		return fmt.Sprintf("%.0f%%", value)
	case "B/s", "B":
		return formatBytes(value)
	case "IO":
		return fmt.Sprintf("%.0f", value)
	case "ms":
		if value >= 10 {
			return fmt.Sprintf("%.0f", value)
		}
		return fmt.Sprintf("%.1f", value)
	case "ops/s", "/s":
		if value >= 10 {
			return fmt.Sprintf("%.1f", value)
		}
		return fmt.Sprintf("%.2f", value)
	default:
		if value >= 10 {
			return fmt.Sprintf("%.1f", value)
		}
		return fmt.Sprintf("%.2f", value)
	}
}

func (m *monitorApp) drawTextInRect(gtx layout.Context, value string, rect image.Rectangle, size unit.Sp, col color.NRGBA, align text.Alignment) {
	if value == "" || rect.Dx() <= 0 || rect.Dy() <= 0 {
		return
	}
	cgtx := gtx
	cgtx.Constraints = layout.Exact(rect.Size())
	// Record the label before pushing the offset transform: Gio's text layout records its own
	// macro while painting glyphs, and nesting that macro inside an active transform stack can
	// cross a macro boundary and panic on later frames.
	macro := op.Record(gtx.Ops)
	label := material.Label(m.theme, size, value)
	label.Color = col
	label.Alignment = align
	label.MaxLines = 1
	label.Layout(cgtx)
	call := macro.Stop()
	trans := op.Offset(rect.Min).Push(gtx.Ops)
	call.Add(gtx.Ops)
	trans.Pop()
}

type chartPlotPoint struct {
	timestamp int64
	value     float64
}

// decimateChartSeries reduces a long sample range to a bounded set of points before drawing.
// Buckets are aligned to absolute Unix time rather than to the first visible sample, so a sliding
// time window does not shift the sampling phase on every update (which used to make noisy graphs
// flicker whenever more than maxPoints samples were visible). Min/max per bucket preserves spikes,
// and the newest sample is always emitted so the value dot stays on the live edge.
func decimateChartSeries(history []Sample, spec chartSpec, series int, window chartWindow, maxPoints int) [][]chartPlotPoint {
	if maxPoints <= 0 {
		maxPoints = 500
	}
	segments := make([][]chartPlotPoint, 0, 1)
	initialCap := len(history)
	if initialCap > 2*maxPoints+1 {
		initialCap = 2*maxPoints + 1
	}
	var current []chartPlotPoint
	closeSegment := func() {
		if len(current) > 0 {
			segments = append(segments, current)
			current = nil
		}
	}
	appendPoint := func(timestamp int64, value float64) {
		current = append(current, chartPlotPoint{timestamp: timestamp, value: value})
	}

	if len(history) <= maxPoints || window.endMs <= window.startMs {
		if initialCap > 0 {
			current = make([]chartPlotPoint, 0, initialCap)
		}
		for _, sample := range history {
			value := spec.Series(sample)[series]
			if value < 0 {
				closeSegment()
				continue
			}
			appendPoint(sample.Timestamp, value)
		}
		closeSegment()
		return segments
	}

	bucketMs := (window.endMs - window.startMs) / int64(maxPoints)
	if bucketMs < 1 {
		bucketMs = 1
	}
	var currentBucket int64
	hasBucket := false
	var minPoint, maxPoint chartPlotPoint
	flush := func() {
		if !hasBucket {
			return
		}
		first, second := minPoint, maxPoint
		if second.timestamp < first.timestamp {
			first, second = second, first
		}
		appendPoint(first.timestamp, first.value)
		if second.timestamp != first.timestamp || second.value != first.value {
			appendPoint(second.timestamp, second.value)
		}
		hasBucket = false
	}

	var lastValid chartPlotPoint
	hasLastValid := false
	if initialCap > 0 {
		current = make([]chartPlotPoint, 0, initialCap)
	}
	for _, sample := range history {
		value := spec.Series(sample)[series]
		if value < 0 {
			flush()
			hasBucket = false
			currentBucket = 0
			closeSegment()
			hasLastValid = false
			continue
		}
		point := chartPlotPoint{timestamp: sample.Timestamp, value: value}
		lastValid = point
		hasLastValid = true
		bucket := sample.Timestamp / bucketMs
		if !hasBucket || bucket != currentBucket {
			flush()
			currentBucket = bucket
			minPoint, maxPoint = point, point
			hasBucket = true
			continue
		}
		if point.value < minPoint.value {
			minPoint = point
		}
		if point.value > maxPoint.value {
			maxPoint = point
		}
	}
	flush()
	if hasLastValid && len(current) > 0 && lastValid.timestamp > current[len(current)-1].timestamp {
		appendPoint(lastValid.timestamp, lastValid.value)
	}
	closeSegment()
	return segments
}

func buildChartSeriesPath(gtx layout.Context, spec chartSpec, series int, history []Sample, window chartWindow, xAtTime func(int64) float32, yAt func(float64) float32) (clip.PathSpec, float32, float32, bool) {
	var path clip.Path
	path.Begin(gtx.Ops)
	hasPoints := false
	lastX, lastY := float32(0), float32(0)
	for _, segment := range decimateChartSeries(history, spec, series, window, 500) {
		segmentStarted := false
		for _, point := range segment {
			x := xAtTime(point.timestamp)
			y := yAt(point.value)
			lastX, lastY = x, y
			hasPoints = true
			if !segmentStarted {
				path.MoveTo(f32.Pt(x, y))
				segmentStarted = true
			} else {
				path.LineTo(f32.Pt(x, y))
			}
		}
	}
	// Always close the path macro, even when every value of this series is unavailable
	// (for example Swap or Network on a server that does not expose it). Leaving Begin open
	// would cross the layout macro boundary and panic on the next layout pop.
	return path.End(), lastX, lastY, hasPoints
}

func (m *monitorApp) drawChart(gtx layout.Context, spec chartSpec, history []Sample, window chartWindow, cores int) layout.Dimensions {
	size := gtx.Constraints.Max
	if size.X < gtx.Dp(unit.Dp(140)) || size.Y < gtx.Dp(unit.Dp(120)) {
		return layout.Dimensions{Size: size}
	}
	width, height := float32(size.X), float32(size.Y)
	paint.FillShape(gtx.Ops, colorBg, clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(unit.Dp(6))).Op(gtx.Ops))

	leftMargin := float32(gtx.Dp(unit.Dp(70)))
	rightMargin := float32(gtx.Dp(unit.Dp(12)))
	topMargin := float32(gtx.Dp(unit.Dp(28)))
	bottomMargin := float32(gtx.Dp(unit.Dp(32)))
	plotW := width - leftMargin - rightMargin
	plotH := height - topMargin - bottomMargin
	if plotW <= 2 || plotH <= 2 {
		return layout.Dimensions{Size: size}
	}

	scale := 1.0
	if spec.Title == "Load average" && cores > 0 {
		scale = float64(cores)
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
		if spec.Warn > 0 && maxValue < spec.Warn*scale*1.25 {
			maxValue = spec.Warn * scale * 1.25
		}
		if spec.Crit > 0 && maxValue < spec.Crit*scale*1.25 {
			maxValue = spec.Crit * scale * 1.25
		}
		maxValue *= 1.1
	}
	yAt := func(value float64) float32 {
		if value < 0 {
			return topMargin + plotH
		}
		return topMargin + plotH - float32(math.Min(value/maxValue, 1.08))*plotH
	}
	xAtTime := func(timestamp int64) float32 {
		if window.endMs <= window.startMs {
			return leftMargin
		}
		fraction := float64(timestamp-window.startMs) / float64(window.endMs-window.startMs)
		if fraction < 0 {
			fraction = 0
		}
		if fraction > 1 {
			fraction = 1
		}
		return leftMargin + float32(fraction)*plotW
	}

	gridThickness := gtx.Dp(unit.Dp(1))
	if gridThickness < 1 {
		gridThickness = 1
	}
	// Horizontal and vertical grid inside the plot area. Grid lines are kept deliberately subtle so
	// they never compete with the metric line.
	for i := 0; i <= 4; i++ {
		y := int(topMargin + plotH*float32(i)/4)
		paint.FillShape(gtx.Ops, colorGrid, clip.Rect{
			Min: image.Pt(int(leftMargin), y),
			Max: image.Pt(int(width-rightMargin), y+gridThickness),
		}.Op())
	}
	for i := 0; i <= 3; i++ {
		x := int(leftMargin + plotW*float32(i)/3)
		paint.FillShape(gtx.Ops, colorGridSubtle, clip.Rect{
			Min: image.Pt(x, int(topMargin)),
			Max: image.Pt(x+gridThickness, int(height-bottomMargin)),
		}.Op())
	}

	// Thresholds are thin dashed lines: visible as reference levels, but not heavy enough to hide
	// the metric curve drawn on top of them.
	drawThreshold := func(value float64, col color.NRGBA) {
		if value <= 0 {
			return
		}
		y := yAt(value)
		if y < topMargin || y > height-bottomMargin {
			return
		}
		thickness := gtx.Dp(unit.Dp(1))
		if thickness < 1 {
			thickness = 1
		}
		dash := float32(gtx.Dp(unit.Dp(7)))
		gap := float32(gtx.Dp(unit.Dp(5)))
		if dash <= 0 {
			dash = 7
		}
		if gap <= 0 {
			gap = 5
		}
		col.A = 170
		for x := leftMargin; x < width-rightMargin; x += dash + gap {
			end := x + dash
			if end > width-rightMargin {
				end = width - rightMargin
			}
			paint.FillShape(gtx.Ops, col, clip.Rect{
				Min: image.Pt(int(x), int(y)),
				Max: image.Pt(int(end), int(y)+thickness),
			}.Op())
		}
	}
	drawThreshold(spec.Warn*scale, colorWarn)
	drawThreshold(spec.Crit*scale, colorCrit)

	// Axis captions: Y describes the measured value and unit, X names the time axis. Rectangles are
	// sized through gtx.Dp so labels stay complete on Retina/HiDPI displays too.
	captionH := gtx.Dp(unit.Dp(18))
	m.drawTextInRect(gtx, chartAxisCaption(spec), image.Rect(2, 0, int(width/2), captionH), 11, colorMuted, text.Start)
	m.drawTextInRect(gtx, "время", image.Rect(int(width/2), 0, int(width)-2, captionH), 11, colorMuted, text.End)

	tickH := gtx.Dp(unit.Dp(16))
	for i := 0; i <= 4; i++ {
		y := float32(int(topMargin + plotH*float32(i)/4))
		value := maxValue * (1 - float64(i)/4)
		rect := image.Rect(0, int(y)-tickH/2, int(leftMargin)-gtx.Dp(unit.Dp(6)), int(y)+tickH/2)
		m.drawTextInRect(gtx, formatAxisValue(value, spec.Unit), rect, 11, colorMuted, text.End)
	}

	// X axis ticks are tied to the selected time window, not to the amount of elapsed data.
	labelH := gtx.Dp(unit.Dp(18))
	labelW := gtx.Dp(unit.Dp(96))
	labelTop := int(height-bottomMargin) + gtx.Dp(unit.Dp(4))
	startTs := window.startMs
	endTs := window.endMs
	if endTs < startTs {
		endTs = startTs
	}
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
		x := int(leftMargin + plotW*float32(i)/3)
		textValue := time.UnixMilli(ts).Format(timeLayout)
		rect := image.Rect(x-labelW/2, labelTop, x+labelW/2, labelTop+labelH)
		align := text.Middle
		if i == 0 {
			rect = image.Rect(int(leftMargin), labelTop, int(leftMargin)+labelW, labelTop+labelH)
			align = text.Start
		} else if i == 3 {
			rect = image.Rect(int(width-rightMargin)-labelW, labelTop, int(width-rightMargin), labelTop+labelH)
			align = text.End
		}
		m.drawTextInRect(gtx, textValue, rect, 11, colorMuted, align)
	}

	if len(history) == 0 {
		emptyH := gtx.Dp(unit.Dp(18))
		midY := int(topMargin + plotH/2)
		m.drawTextInRect(gtx, "нет данных за выбранный период", image.Rect(int(leftMargin), midY-emptyH/2, int(width-rightMargin), midY+emptyH/2), 12, colorMuted, text.Middle)
		return layout.Dimensions{Size: size}
	}

	colors := seriesColors(spec)
	seriesCount := spec.SeriesCount
	for series := 0; series < seriesCount; series++ {
		pathSpec, lastX, lastY, hasPoints := buildChartSeriesPath(gtx, spec, series, history, window, xAtTime, yAt)
		if hasPoints {
			// A dark halo under the colored line keeps it readable where it crosses grid or
			// threshold lines.
			haloWidth := float32(gtx.Dp(unit.Dp(4)))
			lineWidth := float32(gtx.Dp(unit.Dp(2)))
			if haloWidth < 3 {
				haloWidth = 3
			}
			if lineWidth < 1.5 {
				lineWidth = 1.5
			}
			paint.FillShape(gtx.Ops, colorBg, clip.Stroke{Path: pathSpec, Width: haloWidth}.Op())
			col := colors[series%len(colors)]
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: pathSpec, Width: lineWidth}.Op())
			dot := gtx.Dp(unit.Dp(5))
			if dot < 4 {
				dot = 4
			}
			cx := int(lastX) - dot/2
			cy := int(lastY) - dot/2
			minX, maxX := int(leftMargin), int(width-rightMargin)-dot
			minY, maxY := int(topMargin), int(height-bottomMargin)-dot
			if cx < minX {
				cx = minX
			}
			if cx > maxX {
				cx = maxX
			}
			if cy < minY {
				cy = minY
			}
			if cy > maxY {
				cy = maxY
			}
			dotRect := image.Rect(cx, cy, cx+dot, cy+dot)
			paint.FillShape(gtx.Ops, colorBg, clip.UniformRRect(dotRect.Inset(-2), dot/2+2).Op(gtx.Ops))
			paint.FillShape(gtx.Ops, col, clip.UniformRRect(dotRect, dot/2).Op(gtx.Ops))
		}
	}
	return layout.Dimensions{Size: size}
}

func (m *monitorApp) coresCard(gtx layout.Context, sample Sample, hasCurrent bool, cores int, thresholds Thresholds, interactive bool) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, fmt.Sprintf("CPU по ядрам · %d", cores), 15, colorFg)
			}),
		}
		if interactive {
			if len(sample.PerCore) > 0 {
				for len(m.coreClicks) < len(sample.PerCore) && len(m.coreClicks) < 512 {
					m.coreClicks = append(m.coreClicks, widget.Clickable{})
				}
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Нажмите на ядро, чтобы показать выполняющиеся на нём процессы", 12, colorMuted)
					})
				}))
			}
		}
		if !hasCurrent || len(sample.PerCore) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Нет данных по ядрам", 13, colorMuted)
				})
			}))
		} else {
			limit := len(sample.PerCore)
			if limit > 24 {
				limit = 24
			}
			// Two compact columns keep large servers readable without an endless card.
			rowsCount := (limit + 1) / 2
			for row := 0; row < rowsCount; row++ {
				row := row
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						coreWidget := func(index int) layout.Widget {
							return func(gtx layout.Context) layout.Dimensions {
								core := sample.PerCore[index]
								col := colorAccent
								if core.CPU >= thresholds.CPUCrit {
									col = colorCrit
								} else if core.CPU >= thresholds.CPUWarn {
									col = colorWarn
								}
								rowWidget := func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Dp(unit.Dp(42))
											gtx.Constraints.Max.X = gtx.Constraints.Min.X
											return m.label(gtx, core.Name, 12, colorMuted)
										}),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return m.progressBar(gtx, core.CPU, col)
										}),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Dp(unit.Dp(42))
											gtx.Constraints.Max.X = gtx.Constraints.Min.X
											label := material.Label(m.theme, 12, formatPercent(core.CPU))
											label.Color = colorFg
											label.Alignment = text.End
											return label.Layout(gtx)
										}),
									)
								}
								if interactive && index < len(m.coreClicks) {
									click := &m.coreClicks[index]
									if click.Clicked(gtx) {
										m.loadCoreProcesses(coreNumber(core.Name, index), core.Name)
									}
									rowWidget = func(gtx layout.Context) layout.Dimensions {
										return material.Clickable(gtx, click, func(gtx layout.Context) layout.Dimensions {
											return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													gtx.Constraints.Min.X = gtx.Dp(unit.Dp(42))
													gtx.Constraints.Max.X = gtx.Constraints.Min.X
													return m.label(gtx, core.Name, 12, colorMuted)
												}),
												layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
													return m.progressBar(gtx, core.CPU, col)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													gtx.Constraints.Min.X = gtx.Dp(unit.Dp(42))
													gtx.Constraints.Max.X = gtx.Constraints.Min.X
													label := material.Label(m.theme, 12, formatPercent(core.CPU))
													label.Color = colorFg
													label.Alignment = text.End
													return label.Layout(gtx)
												}),
											)
										})
									}
								}
								return rowWidget(gtx)
							}
						}
						left := row * 2
						right := left + 1
						if right >= limit {
							return coreWidget(left)(gtx)
						}
						return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(14))}.Layout(gtx,
							layout.Flexed(1, coreWidget(left)),
							layout.Flexed(1, coreWidget(right)),
						)
					})
				}))
			}
			if len(sample.PerCore) > limit {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, fmt.Sprintf("… и ещё %d ядер", len(sample.PerCore)-limit), 12, colorMuted)
					})
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) disksCard(gtx layout.Context, sample Sample, hasCurrent bool, thresholds Thresholds) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Файловые системы · место и inode", 15, colorFg)
			}),
		}
		if !hasCurrent || len(sample.Disks) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Нет данных по разделам", 13, colorMuted)
				})
			}))
		} else {
			inodeByMount := make(map[string]InodeSample, len(sample.Inodes))
			for _, inode := range sample.Inodes {
				inodeByMount[inode.Mount] = inode
			}
			disks := append([]DiskSample(nil), sample.Disks...)
			sort.SliceStable(disks, func(i, j int) bool {
				if disks[i].Mount == "/" {
					return true
				}
				if disks[j].Mount == "/" {
					return false
				}
				return disks[i].Percent > disks[j].Percent
			})
			limit := len(disks)
			if limit > 6 {
				limit = 6
			}
			for _, disk := range disks[:limit] {
				disk := disk
				freeBytes := disk.TotalBytes - disk.UsedBytes
				if freeBytes < 0 {
					freeBytes = 0
				}
				col := colorGood
				if disk.Percent >= thresholds.DiskCrit {
					col = colorCrit
				} else if disk.Percent >= thresholds.DiskWarn {
					col = colorWarn
				}
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										label := material.Label(m.theme, 13, disk.Mount)
										label.Color = colorFg
										label.MaxLines = 1
										return label.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return m.label(gtx, fmt.Sprintf("свободно %s из %s · %s", formatBytes(freeBytes), formatBytes(disk.TotalBytes), formatPercent(disk.Percent)), 12, colorMuted)
									}),
								)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return m.progressBar(gtx, disk.Percent, col)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								inode, exists := inodeByMount[disk.Mount]
								if !exists {
									return layout.Dimensions{}
								}
								return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									label := material.Label(m.theme, 12, fmt.Sprintf("inode: %s · занято %.0f из %.0f", formatPercent(inode.Percent), inode.Used, inode.Total))
									label.Color = colorMuted
									label.MaxLines = 1
									return label.Layout(gtx)
								})
							}),
						)
					})
				}))
			}
			if len(disks) > limit {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, fmt.Sprintf("… и ещё %d разделов", len(disks)-limit), 12, colorMuted)
					})
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) inodesCard(gtx layout.Context, sample Sample, hasCurrent bool, thresholds Thresholds) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Использование inode по разделам", 15, colorFg)
			}),
		}
		if !hasCurrent || len(sample.Inodes) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Нет данных по inode (df -i)", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		inodes := append([]InodeSample(nil), sample.Inodes...)
		sort.SliceStable(inodes, func(i, j int) bool {
			if inodes[i].Mount == "/" {
				return true
			}
			if inodes[j].Mount == "/" {
				return false
			}
			return inodes[i].Percent > inodes[j].Percent
		})
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(2, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Раздел", 12, colorMuted) }),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Занято", 12, colorMuted) }),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Всего", 12, colorMuted) }),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "inode", 12, colorMuted) }),
				)
			})
		}))
		limit := len(inodes)
		if limit > 12 {
			limit = 12
		}
		for _, inode := range inodes[:limit] {
			inode := inode
			valueColor := colorFg
			if inode.Percent >= thresholds.DiskCrit {
				valueColor = colorCrit
			} else if inode.Percent >= thresholds.DiskWarn {
				valueColor = colorWarn
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(2, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, 13, inode.Mount)
							label.Color = colorFg
							label.MaxLines = 1
							return label.Layout(gtx)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, fmt.Sprintf("%.0f", inode.Used), 13, colorFg)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, fmt.Sprintf("%.0f", inode.Total), 13, colorMuted)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, formatPercent(inode.Percent), 13, valueColor)
						}),
					)
				})
			}))
		}
		if len(inodes) > limit {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, fmt.Sprintf("… и ещё %d разделов", len(inodes)-limit), 12, colorMuted)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) factsCard(gtx layout.Context, sample Sample, hasCurrent bool) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		if !hasCurrent {
			return m.label(gtx, "Ожидание данных…", 14, colorMuted)
		}
		tile := func(title, value, sub string) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, title, 12, colorMuted)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, value, 16, colorFg)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := material.Label(m.theme, 12, sub)
						label.Color = colorMuted
						label.MaxLines = 1
						return label.Layout(gtx)
					}),
				)
			}
		}
		numberOrDash := func(value float64) string {
			if value < 0 {
				return "—"
			}
			return fmt.Sprintf("%.0f", value)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Сводка", 15, colorFg)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(16))}.Layout(gtx,
						layout.Flexed(1, tile("Uptime", formatUptime(sample.Uptime), "с момента загрузки сервера")),
						layout.Flexed(1, tile("Процессы", fmt.Sprintf("%.0f / %.0f", sample.ProcessesRunning, sample.ProcessesTotal), "в работе / всего")),
						layout.Flexed(1, tile("Swap", formatPercent(sample.Swap), fmt.Sprintf("%s из %s", formatBytes(sample.SwapTotalBytes*sample.Swap/100), formatBytes(sample.SwapTotalBytes)))),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(16))}.Layout(gtx,
						layout.Flexed(1, tile("TCP-соединения", numberOrDash(sample.TCPConnections), "inuse по /proc/net/sockstat")),
						layout.Flexed(1, tile("Открытые файлы", numberOrDash(sample.OpenFiles), "по /proc/sys/fs/file-nr")),
						layout.Flexed(1, tile("Пользователи", fmt.Sprintf("%d", len(sample.Users)), loggedUserSummary(sample.Users))),
					)
				})
			}),
		)
	})
}

func loggedUserSummary(users []LoggedUser) string {
	if len(users) == 0 {
		return "нет активных сеансов"
	}
	seen := make(map[string]bool, len(users))
	names := make([]string, 0, len(users))
	for _, user := range users {
		if user.Name == "" || seen[user.Name] {
			continue
		}
		seen[user.Name] = true
		names = append(names, user.Name)
	}
	if len(names) == 0 {
		return "активные сеансы"
	}
	return strings.Join(names, ", ")
}

func (m *monitorApp) usersCard(gtx layout.Context, sample Sample, hasCurrent bool) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, fmt.Sprintf("Пользователи на сервере · %d", len(sample.Users)), 15, colorFg)
			}),
		}
		if !hasCurrent {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Ожидание данных…", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		if len(sample.Users) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Сейчас нет активных интерактивных сеансов (who)", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		cell := func(value string, weight float32, col color.NRGBA) layout.FlexChild {
			return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 13, value)
				label.Color = col
				label.MaxLines = 1
				return label.Layout(gtx)
			})
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					cell("Пользователь", 1.2, colorMuted),
					cell("Терминал", 1, colorMuted),
					cell("Вход", 1.8, colorMuted),
					cell("Откуда", 2, colorMuted),
				)
			})
		}))
		limit := len(sample.Users)
		if limit > 20 {
			limit = 20
		}
		for _, user := range sample.Users[:limit] {
			user := user
			from := user.From
			if from == "" {
				from = "локально"
			}
			loginAt := user.LoginAt
			if loginAt == "" {
				loginAt = "—"
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						cell(user.Name, 1.2, colorFg),
						cell(user.TTY, 1, colorMuted),
						cell(loginAt, 1.8, colorFg),
						cell(from, 2, colorMuted),
					)
				})
			}))
		}
		if len(sample.Users) > limit {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, fmt.Sprintf("… и ещё %d сеансов", len(sample.Users)-limit), 12, colorMuted)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) extraMetricsCard(gtx layout.Context, sample Sample, hasCurrent bool) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Дополнительная диагностика", 15, colorFg)
			}),
		}
		if !hasCurrent {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Ожидание данных…", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		entropy := "—"
		if sample.EntropyBits >= 0 {
			entropy = fmt.Sprintf("%.0f бит", sample.EntropyBits)
		}
		pairs := [][2]string{
			{"PSI CPU avg10", formatPercent(sample.PSICPU)},
			{"PSI RAM avg10", formatPercent(sample.PSIMemory)},
			{"PSI IO avg10", formatPercent(sample.PSIIO)},
			{"PSI RAM full", formatPercent(sample.PSIMemoryFull)},
			{"PSI IO full", formatPercent(sample.PSIIOFull)},
			{"CPU system", formatPercent(sample.CPUSystem)},
			{"CPU softirq", formatPercent(sample.CPUSoftIRQ)},
			{"CPU steal", formatPercent(sample.CPUSteal)},
			{"RAM Cached", formatBytes(sample.MemCachedBytes)},
			{"RAM Dirty", formatBytes(sample.MemDirtyBytes)},
			{"RAM Writeback", formatBytes(sample.MemWritebackBytes)},
			{"RAM Buffers", formatBytes(sample.MemBuffersBytes)},
			{"RAM Slab", formatBytes(sample.MemSlabBytes)},
			{"RAM PageTables", formatBytes(sample.MemPageTablesBytes)},
			{"TCP retrans", formatPerSecond(sample.TCPRetransPerSec)},
			{"TCP retrans %", formatPercent(sample.TCPRetransPercent)},
			{"TCP listen overflows", formatPerSecond(sample.TCPListenOverflowsPerSec)},
			{"TCP listen drops", formatPerSecond(sample.TCPListenDropsPerSec)},
			{"TCP established", formatCount(sample.TCPEstablished)},
			{"Disk queue max", formatCount(sample.DiskQueueMax)},
			{"Disk queue total", formatCount(sample.DiskQueueTotal)},
			{"Entropy", entropy},
			{"Zombie processes", formatCount(sample.ZombieProcesses)},
			{"D-state processes", formatCount(sample.DStateProcesses)},
		}
		for rowStart := 0; rowStart < len(pairs); rowStart += 3 {
			rowStart := rowStart
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cells := make([]layout.FlexChild, 0, 3)
					for col := 0; col < 3; col++ {
						index := rowStart + col
						if index >= len(pairs) {
							cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
							}))
							continue
						}
						pair := pairs[index]
						cells = append(cells, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return m.label(gtx, pair[0], 12, colorMuted)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Inset{Top: unit.Dp(1)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return m.label(gtx, pair[1], 14, colorFg)
									})
								}),
							)
						}))
					}
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(12))}.Layout(gtx, cells...)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) diskIOCard(gtx layout.Context, sample Sample, hasCurrent bool) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Диски · iostat (задержка, IOPS, загрузка)", 15, colorFg)
			}),
		}
		if !hasCurrent || len(sample.DiskIO) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Нет данных по дискам (/proc/diskstats)", 13, colorMuted)
				})
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				summary := fmt.Sprintf("Устройств: %d", len(sample.DiskIO))
				if sample.DiskAwaitAvg >= 0 {
					summary += fmt.Sprintf(" · среднее по дискам: %.1f мс", sample.DiskAwaitAvg)
				}
				if sample.DiskAwaitMax >= 0 {
					summary += fmt.Sprintf(" · макс.: %.1f мс", sample.DiskAwaitMax)
				}
				return m.label(gtx, summary, 12, colorMuted)
			})
		}))
		header := func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				cell := func(text string, weight float32) layout.FlexChild {
					return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, text, 11, colorMuted) })
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					cell("Устройство", 1.4),
					cell("r/s", 0.7),
					cell("w/s", 0.7),
					cell("await", 0.8),
					cell("r_await", 0.9),
					cell("w_await", 0.9),
					cell("%util", 0.7),
					cell("очередь", 0.7),
					cell("Чтение", 0.9),
					cell("Запись", 0.9),
				)
			})
		}
		children = append(children, layout.Rigid(header))
		disks := append([]DiskIOMetric(nil), sample.DiskIO...)
		for _, disk := range disks {
			disk := disk
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					cell := func(text string, weight float32, col color.NRGBA, size unit.Sp) layout.FlexChild {
						return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
							label := material.Label(m.theme, size, text)
							label.Color = col
							label.MaxLines = 1
							return label.Layout(gtx)
						})
					}
					utilColor := colorFg
					awaitColor := colorFg
					if disk.Util >= 90 {
						utilColor = colorCrit
					} else if disk.Util >= 75 {
						utilColor = colorWarn
					}
					if disk.AwaitMs >= 100 {
						awaitColor = colorCrit
					} else if disk.AwaitMs >= 20 {
						awaitColor = colorWarn
					}
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						cell(disk.Device, 1.4, colorFg, 11),
						cell(fmt.Sprintf("%.1f", disk.ReadIOPS), 0.7, colorFg, 10),
						cell(fmt.Sprintf("%.1f", disk.WriteIOPS), 0.7, colorFg, 10),
						cell(fmt.Sprintf("%.1f", disk.AwaitMs), 0.8, awaitColor, 10),
						cell(fmt.Sprintf("%.1f", disk.ReadAwaitMs), 0.9, colorMuted, 10),
						cell(fmt.Sprintf("%.1f", disk.WriteAwaitMs), 0.9, colorMuted, 10),
						cell(formatPercent(disk.Util), 0.7, utilColor, 10),
						cell(formatCount(disk.QueueDepth), 0.7, colorFg, 10),
						cell(formatRate(disk.ReadBytesPerSec), 0.9, colorMuted, 10),
						cell(formatRate(disk.WriteBytesPerSec), 0.9, colorMuted, 10),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) progressBar(gtx layout.Context, percent float64, col color.NRGBA) layout.Dimensions {
	height := gtx.Dp(unit.Dp(7))
	width := gtx.Constraints.Max.X
	if width < 1 {
		width = 1
	}
	gtx.Constraints.Min = image.Pt(width, height)
	gtx.Constraints.Max = image.Pt(width, height)
	paint.FillShape(gtx.Ops, colorTrack, clip.UniformRRect(image.Rect(0, 0, width, height), height/2).Op(gtx.Ops))
	if percent > 0 {
		if percent > 100 {
			percent = 100
		}
		fillWidth := int(float64(width) * percent / 100)
		if fillWidth < 1 {
			fillWidth = 1
		}
		paint.FillShape(gtx.Ops, col, clip.UniformRRect(image.Rect(0, 0, fillWidth, height), height/2).Op(gtx.Ops))
	}
	return layout.Dimensions{Size: image.Pt(width, height)}
}

// ---------------------------------------------------------------------------
// Details page
// ---------------------------------------------------------------------------

func (m *monitorApp) layoutDetails(gtx layout.Context) layout.Dimensions {
	m.mu.RLock()
	sample := m.current
	hasCurrent := m.hasCurrent
	historyLen := len(m.history)
	thresholds := m.thresholds
	coreProcessesCore := m.coreProcessesCore
	m.mu.RUnlock()
	if !hasCurrent {
		return layout.UniformInset(unit.Dp(16)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return m.label(gtx, "Ожидание данных сервера…", 15, colorMuted)
		})
	}
	cores := sample.Cores
	if cores <= 0 {
		cores = 1
	}
	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return m.statCard(gtx, "CPU / IOWait", formatPercent(sample.CPU), []string{
						fmt.Sprintf("IOWait: %s", formatPercent(sample.IOWait)),
						fmt.Sprintf("Ядер: %d · порог %.0f%% / %.0f%%", cores, thresholds.CPUWarn, thresholds.CPUCrit),
					}, chartStatus(chartSpec{Title: "CPU", Warn: thresholds.CPUWarn, Crit: thresholds.CPUCrit}, sample, cores))
				},
				func(gtx layout.Context) layout.Dimensions {
					return m.statCard(gtx, "Load average", fmt.Sprintf("%s / %s / %s", formatLoad(sample.Load1), formatLoad(sample.Load5), formatLoad(sample.Load15)), []string{
						"1 мин / 5 мин / 15 мин",
						fmt.Sprintf("Порог: %.2f / %.2f на ядро (%.1f / %.1f при %d ядрах)", thresholds.LoadPerCoreWarn, thresholds.LoadPerCoreCrit, thresholds.LoadPerCoreWarn*float64(cores), thresholds.LoadPerCoreCrit*float64(cores), cores),
					}, chartStatus(chartSpec{Title: "Load average", Warn: thresholds.LoadPerCoreWarn, Crit: thresholds.LoadPerCoreCrit}, sample, cores))
				},
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return m.statCard(gtx, "RAM / Swap", formatPercent(sample.Memory), []string{
						fmt.Sprintf("Занято %s из %s", formatBytes(sample.MemTotalBytes*sample.Memory/100), formatBytes(sample.MemTotalBytes)),
						fmt.Sprintf("Swap: %s из %s (%s)", formatBytes(sample.SwapTotalBytes*sample.Swap/100), formatBytes(sample.SwapTotalBytes), formatPercent(sample.Swap)),
						fmt.Sprintf("Порог RAM: %.0f%% / %.0f%%", thresholds.RAMWarn, thresholds.RAMCrit),
					}, chartStatus(chartSpec{Title: "Memory / Swap", Warn: thresholds.RAMWarn, Crit: thresholds.RAMCrit}, sample, cores))
				},
				func(gtx layout.Context) layout.Dimensions {
					return m.statCard(gtx, "Диск / и процессы", formatPercent(sample.Disk), []string{
						fmt.Sprintf("Процессы: %.0f в работе / %.0f всего", sample.ProcessesRunning, sample.ProcessesTotal),
						fmt.Sprintf("Uptime: %s", formatUptime(sample.Uptime)),
						fmt.Sprintf("Порог диска: %.0f%% / %.0f%%", thresholds.DiskWarn, thresholds.DiskCrit),
					}, chartStatus(chartSpec{Title: "Disk (/)", Warn: thresholds.DiskWarn, Crit: thresholds.DiskCrit}, sample, cores))
				},
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.dashboardRow(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return m.coresCard(gtx, sample, true, cores, thresholds, true)
				},
				func(gtx layout.Context) layout.Dimensions { return m.disksCard(gtx, sample, true, thresholds) },
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			if coreProcessesCore < 0 {
				return layout.Dimensions{}
			}
			return m.coreProcessesCard(gtx)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.inodesCard(gtx, sample, true, thresholds)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.diskIOCard(gtx, sample, true)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.interfacesCard(gtx, sample)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.usersCard(gtx, sample, true)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.extraMetricsCard(gtx, sample, true)
		},
		func(gtx layout.Context) layout.Dimensions {
			return m.buffersCard(gtx, historyLen, thresholds)
		},
	}
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return m.detailsList.Layout(gtx, len(rows), func(gtx layout.Context, index int) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, rows[index])
		})
	})
}

func (m *monitorApp) statCard(gtx layout.Context, title, value string, lines []string, status string) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		valueColor := colorFg
		switch status {
		case "crit":
			valueColor = colorCrit
		case "warn":
			valueColor = colorWarn
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, title, 14, colorMuted)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, value, 22, valueColor)
				})
			}),
		}
		for _, line := range lines {
			line := line
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := material.Label(m.theme, 13, line)
				label.Color = colorMuted
				label.MaxLines = 2
				return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, label.Layout)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) interfacesCard(gtx layout.Context, sample Sample) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, "Сетевые интерфейсы", 15, colorFg)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.label(gtx, fmt.Sprintf("Итого: ↓ %s · ↑ %s", formatRate(sample.NetworkIn), formatRate(sample.NetworkOut)), 14, colorFg)
					}),
				)
			}),
		}
		if len(sample.Interfaces) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, "Нет данных по интерфейсам", 13, colorMuted)
				})
			}))
		} else {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Интерфейс", 12, colorMuted) }),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Входящий", 12, colorMuted) }),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, "Исходящий", 12, colorMuted) }),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, "Ошибки / потери", 12, colorMuted)
						}),
					)
				})
			}))
			for _, iface := range sample.Interfaces {
				iface := iface
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, iface.Name, 14, colorFg) }),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, formatRate(iface.Rx), 14, colorFg) }),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return m.label(gtx, formatRate(iface.Tx), 14, colorFg) }),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								label := material.Label(m.theme, 14, fmt.Sprintf("%.0f / %.0f в с", iface.Errors, iface.Drops))
								label.Color = colorMuted
								label.MaxLines = 1
								return label.Layout(gtx)
							}),
						)
					})
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (m *monitorApp) buffersCard(gtx layout.Context, historyLen int, thresholds Thresholds) layout.Dimensions {
	return m.card(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.label(gtx, "Буферы и пороги", 15, colorFg)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Gap: gtx.Dp(unit.Dp(24))}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, fmt.Sprintf("История метрик: %d / %d точек (опрос раз в секунду)", historyLen, SampleBufferLimit), 13, colorMuted)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return m.label(gtx, fmt.Sprintf("Буфер логов и инструментов: %d строк", LogBufferLimit), 13, colorMuted)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return m.label(gtx, fmt.Sprintf("Пороги: CPU %.0f/%.0f%% · IO %.0f/%.0f%% · RAM %.0f/%.0f%% · Swap %.0f/%.0f%% · Disk %.0f/%.0f%% · Load %.2f/%.2f на ядро",
						thresholds.CPUWarn, thresholds.CPUCrit, thresholds.IOWaitWarn, thresholds.IOWaitCrit,
						thresholds.RAMWarn, thresholds.RAMCrit, thresholds.SwapWarn, thresholds.SwapCrit,
						thresholds.DiskWarn, thresholds.DiskCrit, thresholds.LoadPerCoreWarn, thresholds.LoadPerCoreCrit), 13, colorMuted)
				})
			}),
		)
	})
}
