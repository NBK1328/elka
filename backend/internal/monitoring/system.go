package monitoring

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

const (
	systemSubtabProcesses = iota
	systemSubtabPorts
	systemSubtabTimers
)

const (
	systemProcessesCommand        = `LC_ALL=C ps -eo pid,ppid,user,pcpu,pmem,rss,stat,etime,args 2>&1`
	systemProcessSnapshotsCommand = `pagesize=$(getconf PAGESIZE 2>/dev/null || echo 4096)
clk=$(getconf CLK_TCK 2>/dev/null || echo 100)
printf '__ELKA_PROC_SNAP_1__\n'
LC_ALL=C awk -v pagesize="$pagesize" -v clk="$clk" '
FILENAME == "/proc/uptime" { print "UPTIME", $1; next }
FILENAME == "/proc/meminfo" && $1 == "MemTotal:" { print "MEMTOTAL", $2; next }
FILENAME ~ /^\/proc\/[0-9]+\/stat$/ {
    line = $0
    pid = line
    sub(/ .*/, "", pid)
    sub(/^.*\) /, "", line)
    split(line, f, " ")
    rss = f[22] * pagesize / 1024
    if (rss < 0) rss = 0
    print "PROC", pid, f[20], f[12] + f[13], rss
    next
}
END { printf "HZ %d\n", clk }
' /proc/uptime /proc/meminfo /proc/[0-9]*/stat 2>/dev/null
printf '__ELKA_PROC_SNAP_2__\n'
sleep 3
LC_ALL=C awk -v pagesize="$pagesize" -v clk="$clk" '
FILENAME == "/proc/uptime" { print "UPTIME", $1; next }
FILENAME == "/proc/meminfo" && $1 == "MemTotal:" { print "MEMTOTAL", $2; next }
FILENAME ~ /^\/proc\/[0-9]+\/stat$/ {
    line = $0
    pid = line
    sub(/ .*/, "", pid)
    sub(/^.*\) /, "", line)
    split(line, f, " ")
    rss = f[22] * pagesize / 1024
    if (rss < 0) rss = 0
    print "PROC", pid, f[20], f[12] + f[13], rss
    next
}
END { printf "HZ %d\n", clk }
' /proc/uptime /proc/meminfo /proc/[0-9]*/stat 2>/dev/null`
	systemPortsCommand           = `LC_ALL=C ss -tulpn 2>&1`
	systemNetstatPortsCommand    = `LC_ALL=C netstat -tulpn 2>&1`
	systemdTimersCommand         = `LC_ALL=C systemctl list-timers --all --no-pager 2>&1`
	systemCronTimersCommand      = `LC_ALL=C sh -c 'printf "__CRON_USER__ %s\n" "$(id -un)"; crontab -l 2>/dev/null; printf "__CRON_FILE__ /etc/crontab\n"; cat /etc/crontab 2>/dev/null; for f in /etc/cron.d/*; do [ -f "$f" ] || continue; printf "__CRON_FILE__ %s\n" "$f"; cat "$f" 2>/dev/null; done' 2>&1`
	systemInfoCommandOutputLimit = 4 * 1024 * 1024
)

type SystemProcess struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float64 `json:"memory"`
	RSSKB   int64   `json:"rssKb"`
	State   string  `json:"state"`
	Elapsed string  `json:"elapsed"`
	Command string  `json:"command"`
}

type SystemPort struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	State    string `json:"state"`
	Process  string `json:"process"`
	PID      int    `json:"pid"`
}

type SystemTimer struct {
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Schedule string `json:"schedule"`
	Next     string `json:"next"`
	Last     string `json:"last"`
	Target   string `json:"target"`
}

var (
	systemdTimerDatePattern  = regexp.MustCompile(`[A-Z][a-z]{2} \d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} \S+`)
	systemPortProcessPattern = regexp.MustCompile(`"([^"]+)",pid=(\d+)`)
	systemCronEnvPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\s*=`)
)

func fetchSystemProcesses(ctx context.Context, client *xssh.Client) ([]SystemProcess, error) {
	output, err := runCommand(ctx, client, systemProcessesCommand, systemInfoCommandOutputLimit)
	processes := parseSystemProcesses(output)
	if err != nil && len(processes) == 0 {
		return nil, newMonitorCommandError("ps", output, err)
	}
	if snapshotOutput, snapshotErr := runCommand(ctx, client, systemProcessSnapshotsCommand, systemInfoCommandOutputLimit); snapshotErr == nil {
		if first, second, ok := parseSystemProcessSnapshots(snapshotOutput); ok {
			applySystemProcessSnapshots(processes, first, second)
		}
	}
	return processes, nil
}

func fetchSystemPorts(ctx context.Context, client *xssh.Client) ([]SystemPort, error) {
	output, ssErr := runCommand(ctx, client, systemPortsCommand, systemInfoCommandOutputLimit)
	ports := parseSystemPorts(output)
	if ssErr == nil {
		return ports, nil
	}
	netstatOutput, netstatErr := runCommand(ctx, client, systemNetstatPortsCommand, systemInfoCommandOutputLimit)
	netstatPorts := parseNetstatPorts(netstatOutput)
	if netstatErr == nil {
		return netstatPorts, nil
	}
	return nil, &monitorCommandError{
		message: fmt.Sprintf("ss: %s; netstat: %s", commandErrorDetail(output, ssErr), commandErrorDetail(netstatOutput, netstatErr)),
		cause:   netstatErr,
	}
}

func fetchSystemTimers(ctx context.Context, client *xssh.Client) ([]SystemTimer, error) {
	systemdOutput, systemdErr := runCommand(ctx, client, systemdTimersCommand, systemInfoCommandOutputLimit)
	timers := parseSystemdTimers(systemdOutput)
	cronOutput, cronErr := runCommand(ctx, client, systemCronTimersCommand, systemInfoCommandOutputLimit)
	cronTimers := parseCronTimers(cronOutput)
	timers = append(timers, cronTimers...)
	if len(timers) == 0 {
		if systemdErr != nil {
			return nil, newMonitorCommandError("systemctl", systemdOutput, systemdErr)
		}
		if cronErr != nil {
			return nil, newMonitorCommandError("cron", cronOutput, cronErr)
		}
	}
	return timers, nil
}

func commandErrorDetail(output string, err error) string {
	detail := strings.TrimSpace(output)
	if detail == "" && err != nil {
		detail = err.Error()
	}
	if detail == "" {
		return "команда завершилась с ошибкой"
	}
	if len(detail) > 300 {
		detail = detail[:300] + "…"
	}
	return detail
}

type monitorCommandError struct {
	message string
	cause   error
}

func (e *monitorCommandError) Error() string { return e.message }
func (e *monitorCommandError) Unwrap() error { return e.cause }

func newMonitorCommandError(prefix, output string, err error) error {
	return &monitorCommandError{
		message: prefix + ": " + commandErrorDetail(output, err),
		cause:   err,
	}
}

func parseSystemProcesses(output string) []SystemProcess {
	processes := make([]SystemProcess, 0, 128)
	pidIndex, ppidIndex, userIndex := 0, 1, 2
	cpuIndex, memoryIndex, rssIndex := 3, 4, 5
	stateIndex, elapsedIndex, commandIndex := 6, 7, 8
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "PID" {
			// Map by header names so the table still works if a different ps build reorders
			// columns or adds a leading marker.
			for index, field := range fields {
				switch strings.ToUpper(field) {
				case "PID":
					pidIndex = index
				case "PPID":
					ppidIndex = index
				case "USER":
					userIndex = index
				case "%CPU", "CPU":
					cpuIndex = index
				case "%MEM", "MEM":
					memoryIndex = index
				case "RSS":
					rssIndex = index
				case "STAT":
					stateIndex = index
				case "ELAPSED", "TIME":
					elapsedIndex = index
				case "COMMAND", "ARGS", "CMD":
					commandIndex = index
				}
			}
			continue
		}
		maxIndex := pidIndex
		for _, index := range []int{ppidIndex, userIndex, cpuIndex, memoryIndex, rssIndex, stateIndex, elapsedIndex, commandIndex} {
			if index > maxIndex {
				maxIndex = index
			}
		}
		if len(fields) <= maxIndex {
			continue
		}
		pid, err := strconv.Atoi(fields[pidIndex])
		if err != nil {
			continue
		}
		ppid, _ := strconv.Atoi(fields[ppidIndex])
		cpu := parseProcessFloat(fields[cpuIndex])
		memory := parseProcessFloat(fields[memoryIndex])
		rssKB, _ := strconv.ParseInt(fields[rssIndex], 10, 64)
		processes = append(processes, SystemProcess{
			PID:     pid,
			PPID:    ppid,
			User:    fields[userIndex],
			CPU:     cpu,
			Memory:  memory,
			RSSKB:   rssKB,
			State:   fields[stateIndex],
			Elapsed: fields[elapsedIndex],
			Command: strings.Join(fields[commandIndex:], " "),
		})
	}
	return processes
}

func parseProcessFloat(value string) float64 {
	number, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(value), ",", "."), 64)
	return number
}

type systemProcSample struct {
	startTime int64
	ticks     int64
	rssKB     float64
}

type systemProcSnapshot struct {
	uptime     float64
	hz         float64
	memTotalKB float64
	processes  map[int]systemProcSample
}

func parseSystemProcessSnapshots(output string) (systemProcSnapshot, systemProcSnapshot, bool) {
	first := systemProcSnapshot{processes: make(map[int]systemProcSample)}
	second := systemProcSnapshot{processes: make(map[int]systemProcSample)}
	current := &first
	seenFirst, seenSecond := false, false
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "__ELKA_PROC_SNAP_1__":
			current = &first
			seenFirst = true
			continue
		case "__ELKA_PROC_SNAP_2__":
			current = &second
			seenSecond = true
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "UPTIME":
			if len(fields) >= 2 {
				current.uptime, _ = strconv.ParseFloat(fields[1], 64)
			}
		case "HZ":
			if len(fields) >= 2 {
				current.hz, _ = strconv.ParseFloat(fields[1], 64)
			}
		case "MEMTOTAL":
			if len(fields) >= 2 {
				current.memTotalKB, _ = strconv.ParseFloat(fields[1], 64)
			}
		case "PROC":
			if len(fields) >= 5 {
				pid, err := strconv.Atoi(fields[1])
				if err != nil {
					continue
				}
				startTime, _ := strconv.ParseInt(fields[2], 10, 64)
				ticks, _ := strconv.ParseInt(fields[3], 10, 64)
				rssKB, _ := strconv.ParseFloat(fields[4], 64)
				current.processes[pid] = systemProcSample{startTime: startTime, ticks: ticks, rssKB: rssKB}
			}
		}
	}
	if !seenFirst || !seenSecond || first.uptime <= 0 || second.uptime <= first.uptime || first.hz <= 0 || len(second.processes) == 0 {
		return first, second, false
	}
	return first, second, true
}

func applySystemProcessSnapshots(processes []SystemProcess, first, second systemProcSnapshot) {
	deltaSeconds := second.uptime - first.uptime
	hz := second.hz
	if hz <= 0 {
		hz = first.hz
	}
	for index := range processes {
		process := &processes[index]
		sample, ok := second.processes[process.PID]
		if !ok {
			continue
		}
		process.RSSKB = int64(sample.rssKB + 0.5)
		if second.memTotalKB > 0 {
			process.Memory = sample.rssKB / second.memTotalKB * 100
		}
		process.CPU = 0
		if deltaSeconds > 0 && hz > 0 {
			if previous, ok := first.processes[process.PID]; ok && previous.startTime == sample.startTime {
				delta := sample.ticks - previous.ticks
				if delta > 0 {
					process.CPU = (float64(delta) / hz) / deltaSeconds * 100
				}
			}
		}
	}
}

func parseSystemPorts(output string) []SystemPort {
	ports := make([]SystemPort, 0, 32)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 6 {
			continue
		}
		protocol := strings.ToLower(fields[0])
		if !strings.HasPrefix(protocol, "tcp") && !strings.HasPrefix(protocol, "udp") && !strings.HasPrefix(protocol, "sctp") {
			continue
		}
		address, port := splitAddressPort(fields[4])
		process, pid := parseSSProcess(strings.Join(fields[6:], " "))
		ports = append(ports, SystemPort{
			Protocol: protocol,
			Address:  address,
			Port:     port,
			State:    fields[1],
			Process:  process,
			PID:      pid,
		})
	}
	return ports
}

func parseNetstatPorts(output string) []SystemPort {
	ports := make([]SystemPort, 0, 32)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 6 {
			continue
		}
		protocol := strings.ToLower(fields[0])
		if !strings.HasPrefix(protocol, "tcp") && !strings.HasPrefix(protocol, "udp") {
			continue
		}
		address, port := splitAddressPort(fields[3])
		state := "UNCONN"
		pidProgram := fields[5]
		if strings.HasPrefix(protocol, "tcp") {
			if len(fields) < 7 {
				continue
			}
			state = fields[5]
			pidProgram = fields[6]
		}
		process, pid := "", 0
		if slash := strings.IndexByte(pidProgram, '/'); slash >= 0 {
			pid, _ = strconv.Atoi(pidProgram[:slash])
			process = pidProgram[slash+1:]
		} else if len(fields) >= 7 {
			process = fields[6]
		}
		ports = append(ports, SystemPort{
			Protocol: protocol,
			Address:  address,
			Port:     port,
			State:    state,
			Process:  process,
			PID:      pid,
		})
	}
	return ports
}

func splitAddressPort(value string) (string, int) {
	index := strings.LastIndex(value, ":")
	if index < 0 {
		return value, 0
	}
	address := value[:index]
	port, _ := strconv.Atoi(value[index+1:])
	return address, port
}

func parseSSProcess(value string) (string, int) {
	matches := systemPortProcessPattern.FindAllStringSubmatch(value, -1)
	if len(matches) == 0 {
		return "", 0
	}
	names := make([]string, 0, len(matches))
	seen := make(map[string]bool)
	pid := 0
	for _, match := range matches {
		name := match[1]
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
		if pid == 0 {
			pid, _ = strconv.Atoi(match[2])
		}
	}
	return strings.Join(names, ", "), pid
}

func parseSystemdTimers(output string) []SystemTimer {
	timers := make([]SystemTimer, 0, 16)
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "NEXT") || strings.Contains(trimmed, "timers listed") {
			continue
		}
		fields := strings.Fields(trimmed)
		unitIndex := -1
		for index, field := range fields {
			if strings.HasSuffix(field, ".timer") {
				unitIndex = index
				break
			}
		}
		if unitIndex < 0 {
			continue
		}
		target := ""
		if unitIndex+1 < len(fields) {
			target = fields[unitIndex+1]
		}
		prefix := strings.Join(fields[:unitIndex], " ")
		dates := systemdTimerDatePattern.FindAllStringIndex(prefix, -1)
		next, last := "—", "—"
		if len(dates) > 0 {
			if dates[0][0] == 0 {
				next = prefix[dates[0][0]:dates[0][1]]
				if len(dates) > 1 {
					last = prefix[dates[1][0]:dates[1][1]]
				}
			} else {
				last = prefix[dates[0][0]:dates[0][1]]
			}
		}
		timers = append(timers, SystemTimer{
			Kind:     "systemd",
			Source:   fields[unitIndex],
			Schedule: "—",
			Next:     next,
			Last:     last,
			Target:   target,
		})
	}
	return timers
}

func parseCronTimers(output string) []SystemTimer {
	timers := make([]SystemTimer, 0, 16)
	source := "crontab"
	sourceHasUser := false
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "__CRON_USER__ "):
			user := strings.TrimSpace(strings.TrimPrefix(trimmed, "__CRON_USER__ "))
			if user == "" {
				user = "user"
			}
			source = "crontab (" + user + ")"
			sourceHasUser = false
			continue
		case strings.HasPrefix(trimmed, "__CRON_FILE__ "):
			source = strings.TrimSpace(strings.TrimPrefix(trimmed, "__CRON_FILE__ "))
			sourceHasUser = true
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || systemCronEnvPattern.MatchString(trimmed) {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		var schedule string
		var rest []string
		if strings.HasPrefix(fields[0], "@") {
			schedule = fields[0]
			rest = fields[1:]
		} else {
			if len(fields) < 6 {
				continue
			}
			schedule = strings.Join(fields[:5], " ")
			rest = fields[5:]
		}
		if len(rest) == 0 {
			continue
		}
		label := source
		if sourceHasUser {
			if len(rest) < 2 {
				continue
			}
			label = source + " (" + rest[0] + ")"
			rest = rest[1:]
		}
		timers = append(timers, SystemTimer{
			Kind:     "cron",
			Source:   label,
			Schedule: schedule,
			Next:     "—",
			Last:     "—",
			Target:   strings.Join(rest, " "),
		})
	}
	return timers
}

func filterSystemProcesses(items []SystemProcess, query string) []SystemProcess {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]SystemProcess, 0, len(items))
	for _, item := range items {
		if query != "" {
			haystack := strings.ToLower(fmt.Sprintf("%d %d %s %.1f %.1f %s %s %s", item.PID, item.PPID, item.User, item.CPU, item.Memory, item.State, item.Elapsed, item.Command))
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func sortSystemProcesses(items []SystemProcess, column int, desc bool) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a == b {
			return false
		}
		var less, equal bool
		switch column {
		case 0:
			less = a.PID < b.PID
			equal = a.PID == b.PID
		case 1:
			less = strings.ToLower(a.User) < strings.ToLower(b.User)
			equal = strings.EqualFold(a.User, b.User)
		case 2:
			less = a.CPU < b.CPU
			equal = a.CPU == b.CPU
		case 3:
			less = a.Memory < b.Memory
			equal = a.Memory == b.Memory
		case 4:
			less = a.RSSKB < b.RSSKB
			equal = a.RSSKB == b.RSSKB
		case 5:
			less = a.State < b.State
			equal = a.State == b.State
		case 6:
			less = a.Elapsed < b.Elapsed
			equal = a.Elapsed == b.Elapsed
		default:
			less = strings.ToLower(a.Command) < strings.ToLower(b.Command)
			equal = strings.EqualFold(a.Command, b.Command)
		}
		if equal {
			return false
		}
		if desc {
			return !less
		}
		return less
	})
}

func filterSystemPorts(items []SystemPort, query string) []SystemPort {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]SystemPort, 0, len(items))
	for _, item := range items {
		if query != "" {
			haystack := strings.ToLower(fmt.Sprintf("%s %s %d %s %s %d", item.Protocol, item.Address, item.Port, item.State, item.Process, item.PID))
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func sortSystemPorts(items []SystemPort, column int, desc bool) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a == b {
			return false
		}
		var less, equal bool
		switch column {
		case 0:
			less = strings.ToLower(a.Protocol) < strings.ToLower(b.Protocol)
			equal = strings.EqualFold(a.Protocol, b.Protocol)
		case 1:
			less = strings.ToLower(a.Address) < strings.ToLower(b.Address)
			equal = strings.EqualFold(a.Address, b.Address)
		case 2:
			less = a.Port < b.Port
			equal = a.Port == b.Port
		case 3:
			less = strings.ToLower(a.State) < strings.ToLower(b.State)
			equal = strings.EqualFold(a.State, b.State)
		case 4:
			less = a.PID < b.PID
			equal = a.PID == b.PID
		default:
			less = strings.ToLower(a.Process) < strings.ToLower(b.Process)
			equal = strings.EqualFold(a.Process, b.Process)
		}
		if equal {
			return false
		}
		if desc {
			return !less
		}
		return less
	})
}

func filterSystemTimers(items []SystemTimer, query string) []SystemTimer {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]SystemTimer, 0, len(items))
	for _, item := range items {
		if query != "" {
			haystack := strings.ToLower(strings.Join([]string{item.Kind, item.Source, item.Schedule, item.Next, item.Last, item.Target}, " "))
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func sortSystemTimers(items []SystemTimer, column int, desc bool) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a == b {
			return false
		}
		field := func(item SystemTimer) string {
			switch column {
			case 0:
				return item.Kind
			case 1:
				return item.Source
			case 2:
				return item.Schedule
			case 3:
				return item.Next
			case 4:
				return item.Last
			default:
				return item.Target
			}
		}
		left, right := strings.ToLower(field(a)), strings.ToLower(field(b))
		if left == right {
			return false
		}
		if desc {
			return left > right
		}
		return left < right
	})
}

func systemProcessDetail(process SystemProcess) string {
	return strings.Join([]string{
		fmt.Sprintf("PID: %d (PPID: %d)", process.PID, process.PPID),
		fmt.Sprintf("Пользователь: %s", process.User),
		fmt.Sprintf("CPU: %.1f%% · MEM: %.1f%% · RSS: %s (%d КБ)", process.CPU, process.Memory, formatBytes(float64(process.RSSKB)*1024), process.RSSKB),
		fmt.Sprintf("Состояние: %s · Время работы: %s", process.State, process.Elapsed),
		fmt.Sprintf("Команда: %s", process.Command),
	}, "\n")
}

func systemPortDetail(port SystemPort) string {
	pid, process := "—", port.Process
	if port.PID > 0 {
		pid = strconv.Itoa(port.PID)
	}
	if process == "" {
		process = "—"
	}
	return strings.Join([]string{
		fmt.Sprintf("Протокол: %s", port.Protocol),
		fmt.Sprintf("Адрес: %s", port.Address),
		fmt.Sprintf("Порт: %d", port.Port),
		fmt.Sprintf("Состояние: %s", port.State),
		fmt.Sprintf("PID: %s", pid),
		fmt.Sprintf("Процесс: %s", process),
	}, "\n")
}

func systemTimerDetail(timer SystemTimer) string {
	return strings.Join([]string{
		fmt.Sprintf("Тип: %s", timer.Kind),
		fmt.Sprintf("Источник: %s", timer.Source),
		fmt.Sprintf("Расписание: %s", timer.Schedule),
		fmt.Sprintf("Следующий запуск: %s", timer.Next),
		fmt.Sprintf("Последний запуск: %s", timer.Last),
		fmt.Sprintf("Команда / запускает: %s", timer.Target),
	}, "\n")
}

func systemPortKey(port SystemPort) string {
	return fmt.Sprintf("%s|%s|%d|%s|%d|%s", port.Protocol, port.Address, port.Port, port.State, port.PID, port.Process)
}

func systemTimerKey(timer SystemTimer) string {
	return strings.Join([]string{timer.Kind, timer.Source, timer.Schedule, timer.Next, timer.Last, timer.Target}, "|")
}

func systemProcessesText(processes []SystemProcess) string {
	var b strings.Builder
	b.WriteString("PID\tПользователь\tCPU %\tMEM %\tRSS\tСостояние\tВремя работы\tКоманда\n")
	for _, process := range processes {
		fmt.Fprintf(&b, "%d\t%s\t%.1f\t%.1f\t%s\t%s\t%s\t%s\n",
			process.PID, process.User, process.CPU, process.Memory,
			formatBytes(float64(process.RSSKB)*1024), process.State, process.Elapsed, process.Command)
	}
	return strings.TrimRight(b.String(), "\n")
}

func systemPortsText(ports []SystemPort) string {
	var b strings.Builder
	b.WriteString("Протокол\tАдрес\tПорт\tСостояние\tPID\tПроцесс\n")
	for _, port := range ports {
		pid := "—"
		if port.PID > 0 {
			pid = strconv.Itoa(port.PID)
		}
		process := port.Process
		if process == "" {
			process = "—"
		}
		fmt.Fprintf(&b, "%s\t%s\t%d\t%s\t%s\t%s\n", port.Protocol, port.Address, port.Port, port.State, pid, process)
	}
	return strings.TrimRight(b.String(), "\n")
}

func systemTimersText(timers []SystemTimer) string {
	var b strings.Builder
	b.WriteString("Тип\tИсточник\tРасписание\tСледующий запуск\tПоследний запуск\tКоманда / запускает\n")
	for _, timer := range timers {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\n", timer.Kind, timer.Source, timer.Schedule, timer.Next, timer.Last, timer.Target)
	}
	return strings.TrimRight(b.String(), "\n")
}
