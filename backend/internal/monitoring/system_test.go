package monitoring

import (
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestParseSystemProcessesAndSort(t *testing.T) {
	output := `  PID  PPID USER       %CPU %MEM   RSS STAT     ELAPSED COMMAND
    1     0 root        0.0  0.1 12000 Ss       10-02:03:04 /sbin/init
 4242     1 www-data   12.5  3.4 102400 Sl       02:15 nginx: worker process
 1000   900 postgres    4.0  8.0 204800 S        1-03:00:00 postgres -D /var/lib/postgresql
`
	processes := parseSystemProcesses(output)
	if len(processes) != 3 {
		t.Fatalf("expected 3 processes, got %d: %+v", len(processes), processes)
	}
	if processes[1].PID != 4242 || processes[1].User != "www-data" || processes[1].CPU != 12.5 || processes[1].Memory != 3.4 || processes[1].RSSKB != 102400 || processes[1].State != "Sl" || processes[1].Elapsed != "02:15" {
		t.Fatalf("unexpected process metadata: %+v", processes[1])
	}
	if processes[1].Command != "nginx: worker process" {
		t.Fatalf("command was not preserved: %q", processes[1].Command)
	}
	sortSystemProcesses(processes, 2, true)
	if processes[0].PID != 4242 || processes[1].PID != 1000 || processes[2].PID != 1 {
		t.Fatalf("CPU descending sort is wrong: %+v", processes)
	}
	sortSystemProcesses(processes, 0, false)
	if processes[0].PID != 1 || processes[1].PID != 1000 || processes[2].PID != 4242 {
		t.Fatalf("PID ascending sort is wrong: %+v", processes)
	}
	filtered := filterSystemProcesses(processes, "nginx")
	if len(filtered) != 1 || filtered[0].PID != 4242 {
		t.Fatalf("process filter is wrong: %+v", filtered)
	}
	text := systemProcessesText(processes)
	if !containsAll(text, "PID\tПользователь", "4242", "nginx: worker process") {
		t.Fatalf("process text report is incomplete: %s", text)
	}
}

func TestParseSystemPorts(t *testing.T) {
	output := `Netid State  Recv-Q Send-Q Local Address:Port  Peer Address:Port Process
tcp   LISTEN 0      4096   0.0.0.0:22          0.0.0.0:*         users:(("sshd",pid=1234,fd=3))
tcp   LISTEN 0      511    [::]:443            [::]:*            users:(("nginx",pid=555,fd=6),("nginx",pid=556,fd=7))
udp   UNCONN 0      0      127.0.0.53%lo:53    0.0.0.0:*         users:(("systemd-resolve",pid=700,fd=12))
`
	ports := parseSystemPorts(output)
	if len(ports) != 3 {
		t.Fatalf("expected 3 ports, got %d: %+v", len(ports), ports)
	}
	if ports[0].Protocol != "tcp" || ports[0].Address != "0.0.0.0" || ports[0].Port != 22 || ports[0].State != "LISTEN" || ports[0].Process != "sshd" || ports[0].PID != 1234 {
		t.Fatalf("unexpected TCP port: %+v", ports[0])
	}
	if ports[1].Address != "[::]" || ports[1].Port != 443 || ports[1].Process != "nginx" || ports[1].PID != 555 {
		t.Fatalf("unexpected IPv6/multi-process port: %+v", ports[1])
	}
	if ports[2].Protocol != "udp" || ports[2].Port != 53 || ports[2].State != "UNCONN" || ports[2].Process != "systemd-resolve" {
		t.Fatalf("unexpected UDP port: %+v", ports[2])
	}
	sortSystemPorts(ports, 2, false)
	if ports[0].Port != 22 || ports[1].Port != 53 || ports[2].Port != 443 {
		t.Fatalf("port ascending sort is wrong: %+v", ports)
	}
	sortSystemPorts(ports, 2, true)
	if ports[0].Port != 443 || ports[2].Port != 22 {
		t.Fatalf("port descending sort is wrong: %+v", ports)
	}
	filtered := filterSystemPorts(ports, "nginx")
	if len(filtered) != 1 || filtered[0].Port != 443 {
		t.Fatalf("port filter is wrong: %+v", filtered)
	}
	text := systemPortsText(ports)
	if !containsAll(text, "Протокол\tАдрес", "0.0.0.0", "sshd") {
		t.Fatalf("ports text report is incomplete: %s", text)
	}
}

func TestParseNetstatPortsFallback(t *testing.T) {
	output := `Active Internet connections (only servers)
Proto Recv-Q Send-Q Local Address           Foreign Address         State       PID/Program name
tcp        0      0 0.0.0.0:22              0.0.0.0:*               LISTEN      1234/sshd
tcp6       0      0 :::80                   :::*                    LISTEN      2222/nginx
udp        0      0 127.0.0.53:53           0.0.0.0:*                           700/systemd-resolve
`
	ports := parseNetstatPorts(output)
	if len(ports) != 3 {
		t.Fatalf("expected 3 netstat ports, got %d: %+v", len(ports), ports)
	}
	if ports[0].Protocol != "tcp" || ports[0].Port != 22 || ports[0].PID != 1234 || ports[0].Process != "sshd" {
		t.Fatalf("unexpected netstat tcp port: %+v", ports[0])
	}
	if ports[1].Address != "::" || ports[1].Port != 80 || ports[1].Process != "nginx" {
		t.Fatalf("unexpected netstat tcp6 port: %+v", ports[1])
	}
	if ports[2].Protocol != "udp" || ports[2].Port != 53 || ports[2].State != "UNCONN" || ports[2].PID != 700 {
		t.Fatalf("unexpected netstat udp port: %+v", ports[2])
	}
}

func TestParseSystemdAndCronTimers(t *testing.T) {
	systemdOutput := `NEXT                         LEFT          LAST                         PASSED       UNIT                         ACTIVATES
Wed 2026-01-07 06:00:00 UTC  1h 2min       Tue 2026-01-06 06:00:00 UTC  22h          apt-daily.timer              apt-daily.service
n/a                          n/a           Tue 2026-01-06 06:00:00 UTC  2h ago       backup.timer                 backup.service
n/a                          n/a           n/a                          n/a          idle.timer                   idle.service
3 timers listed.
`
	timers := parseSystemdTimers(systemdOutput)
	if len(timers) != 3 {
		t.Fatalf("expected 3 systemd timers, got %d: %+v", len(timers), timers)
	}
	if timers[0].Kind != "systemd" || timers[0].Source != "apt-daily.timer" || timers[0].Next != "Wed 2026-01-07 06:00:00 UTC" || timers[0].Last != "Tue 2026-01-06 06:00:00 UTC" || timers[0].Target != "apt-daily.service" {
		t.Fatalf("unexpected systemd timer: %+v", timers[0])
	}
	if timers[1].Source != "backup.timer" || timers[1].Next != "—" || timers[1].Last != "Tue 2026-01-06 06:00:00 UTC" {
		t.Fatalf("unexpected timer without next run: %+v", timers[1])
	}
	if timers[2].Source != "idle.timer" || timers[2].Next != "—" || timers[2].Last != "—" || timers[2].Target != "idle.service" {
		t.Fatalf("unexpected n/a systemd timer: %+v", timers[2])
	}

	cronOutput := `__CRON_USER__ deploy
SHELL=/bin/sh
# daily backup
0 2 * * * /home/deploy/backup.sh
@reboot /home/deploy/start.sh
__CRON_FILE__ /etc/crontab
17 * * * * root cd / && run-parts --report /etc/cron.hourly
__CRON_FILE__ /etc/cron.d/app
*/5 * * * * app /usr/local/bin/app-cron --flag
`
	cron := parseCronTimers(cronOutput)
	if len(cron) != 4 {
		t.Fatalf("expected 4 cron entries, got %d: %+v", len(cron), cron)
	}
	if cron[0].Kind != "cron" || cron[0].Source != "crontab (deploy)" || cron[0].Schedule != "0 2 * * *" || cron[0].Target != "/home/deploy/backup.sh" {
		t.Fatalf("unexpected user cron entry: %+v", cron[0])
	}
	if cron[1].Schedule != "@reboot" || cron[1].Target != "/home/deploy/start.sh" {
		t.Fatalf("unexpected @reboot cron entry: %+v", cron[1])
	}
	if cron[2].Source != "/etc/crontab (root)" || cron[2].Target != "cd / && run-parts --report /etc/cron.hourly" {
		t.Fatalf("unexpected /etc/crontab entry: %+v", cron[2])
	}
	if cron[3].Source != "/etc/cron.d/app (app)" || cron[3].Schedule != "*/5 * * * *" || cron[3].Target != "/usr/local/bin/app-cron --flag" {
		t.Fatalf("unexpected /etc/cron.d entry: %+v", cron[3])
	}

	all := append(timers, cron...)
	filtered := filterSystemTimers(all, "backup")
	if len(filtered) != 2 {
		t.Fatalf("timer filter is wrong: %+v", filtered)
	}
	sortSystemTimers(all, 1, false)
	if all[0].Source != "/etc/cron.d/app (app)" {
		t.Fatalf("timer source sort is wrong: %+v", all[0])
	}
	text := systemTimersText(all)
	if !containsAll(text, "Тип\tИсточник", "apt-daily.timer", "crontab (deploy)") {
		t.Fatalf("timers text report is incomplete: %s", text)
	}
	detail := systemTimerDetail(cron[2])
	if !containsAll(detail, "Источник: /etc/crontab (root)", "Команда / запускает: cd / && run-parts --report /etc/cron.hourly") {
		t.Fatalf("timer detail must not truncate the command: %s", detail)
	}
}

func TestDecimateChartSeriesIsStableWhenWindowSlides(t *testing.T) {
	const count = 1300
	start := int64(1_800_000_000_000)
	history := make([]Sample, 0, count)
	for i := 0; i < count; i++ {
		history = append(history, Sample{Timestamp: start + int64(i)*700, CPU: float64((i*37)%100) + float64(i%7)/10})
	}
	spec := chartSpec{Title: "CPU", SeriesCount: 1, Series: func(s Sample) [4]float64 { return [4]float64{s.CPU} }}
	maxPoints := 500
	spanMs := int64(10 * 60 * 1000)
	end1 := history[900].Timestamp
	end2 := history[901].Timestamp

	window1 := chartWindow{startMs: end1 - spanMs, endMs: end1}
	window2 := chartWindow{startMs: end2 - spanMs, endMs: end2}
	visible1 := history[43:901]
	visible2 := history[44:902]
	// Sanity check that both slices are what buildChartWindow would see when the window
	// slides one sample to the right.
	if got, _ := buildChartWindow(history[:901], 10, end1); len(got) != len(visible1) {
		t.Fatalf("unexpected first visible slice: %d vs %d", len(got), len(visible1))
	}
	if got, _ := buildChartWindow(history[:902], 10, end2); len(got) != len(visible2) {
		t.Fatalf("unexpected second visible slice: %d vs %d", len(got), len(visible2))
	}
	segments1 := decimateChartSeries(visible1, spec, 0, window1, maxPoints, 5000)
	segments2 := decimateChartSeries(visible2, spec, 0, window2, maxPoints, 5000)
	if len(segments1) == 0 || len(segments2) == 0 {
		t.Fatal("expected decimated chart points")
	}
	if len(segments1[0]) > 2*maxPoints+1 {
		t.Fatalf("too many decimated points: %d", len(segments1[0]))
	}
	values1 := make(map[int64]float64, len(segments1[0]))
	for _, point := range segments1[0] {
		values1[point.timestamp] = point.value
	}
	values2 := make(map[int64]float64, len(segments2[0]))
	for _, point := range segments2[0] {
		values2[point.timestamp] = point.value
	}
	bucketMs := spanMs / int64(maxPoints)
	common := 0
	for timestamp, value := range values1 {
		if timestamp < window2.startMs+2*bucketMs || timestamp > end1-2*bucketMs {
			continue
		}
		other, ok := values2[timestamp]
		if !ok || other != value {
			t.Fatalf("decimated point at %d changed when the window slid: %v vs %v (present=%t)", timestamp, value, other, ok)
		}
		common++
	}
	if common < 100 {
		t.Fatalf("expected many stable interior points, got %d", common)
	}

	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	drawWindow := chartWindow{startMs: history[0].Timestamp, endMs: history[len(history)-1].Timestamp}
	_, lastX, lastY, hasPoints := buildChartSeriesPath(gtx, spec, 0, history, drawWindow, 5000, func(ts int64) float32 {
		return float32(ts - drawWindow.startMs)
	}, func(value float64) float32 {
		return float32(value)
	})
	if !hasPoints {
		t.Fatal("chart series path has no points and would draw no line")
	}
	if lastX <= 0 || lastY <= 0 {
		t.Fatalf("unexpected last chart point: %v/%v", lastX, lastY)
	}
}

func TestSystemProcessSnapshotsComputeCurrentCPUAndMemory(t *testing.T) {
	output := `__PROC_SNAP_1__
UPTIME 100.0
HZ 100
MEMTOTAL 8000000
PROC 42 100 500 2048
__PROC_SNAP_2__
UPTIME 101.0
HZ 100
MEMTOTAL 8000000
PROC 42 100 550 4096
`
	first, second, ok := parseSystemProcessSnapshots(output)
	if !ok {
		t.Fatalf("snapshots were not parsed: %+v %+v", first, second)
	}
	processes := []SystemProcess{
		{PID: 42, CPU: 99, Memory: 88, RSSKB: 999},
		{PID: 43, CPU: 5, Memory: 1, RSSKB: 10},
	}
	applySystemProcessSnapshots(processes, first, second)
	if processes[0].CPU < 49.9 || processes[0].CPU > 50.1 {
		t.Fatalf("expected current CPU 50%%, got %v", processes[0].CPU)
	}
	if processes[0].RSSKB != 4096 || processes[0].Memory < 0.051 || processes[0].Memory > 0.052 {
		t.Fatalf("unexpected current memory: %+v", processes[0])
	}
	if processes[1].CPU != 5 || processes[1].RSSKB != 10 {
		t.Fatalf("processes missing from snapshots must keep ps fallback values: %+v", processes[1])
	}
}

func TestParseSystemProcessesAcceptsCommaDecimalsAndReorderedHeader(t *testing.T) {
	output := `PID PPID USER %CPU %MEM RSS STAT ELAPSED COMMAND
42 1 app 12,5 3,4 2048 Sl 01:02 worker --flag
`
	processes := parseSystemProcesses(output)
	if len(processes) != 1 {
		t.Fatalf("expected one process, got %+v", processes)
	}
	if processes[0].CPU != 12.5 || processes[0].Memory != 3.4 || processes[0].RSSKB != 2048 || processes[0].Command != "worker --flag" {
		t.Fatalf("unexpected process values: %+v", processes[0])
	}
}

func containsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		found := false
		for index := 0; index+len(needle) <= len(value); index++ {
			if value[index:index+len(needle)] == needle {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
