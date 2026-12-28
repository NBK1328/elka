package monitoring

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	xssh "golang.org/x/crypto/ssh"
)

// shellQuote wraps an arbitrary string in single quotes for a POSIX shell. Single quotes are
// escaped as '\” so user-supplied paths, patterns and BPF expressions cannot inject commands.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max > 0 {
		remaining := b.max - b.buf.Len()
		if remaining <= 0 {
			return len(p), nil
		}
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
			return len(p), nil
		}
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runCommand runs a one-shot command on a fresh SSH channel. The output is bounded because a
// mistaken journalctl line count or grep on a huge file must not be able to fill the window.
func runCommand(ctx context.Context, client *xssh.Client, command string, limit int) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("open SSH channel: %w", err)
	}
	defer func() { _ = session.Close() }()

	buffer := &limitedBuffer{max: limit}
	session.Stdout = buffer
	session.Stderr = buffer

	done := make(chan error, 1)
	go func() {
		done <- session.Run(command)
	}()
	select {
	case <-ctx.Done():
		_ = session.Close()
		<-done
		return buffer.String(), ctx.Err()
	case err := <-done:
		return buffer.String(), err
	}
}

// streamLines runs a long-lived command and passes each stdout/stderr line to onLine. Cancelling
// the context closes the channel, which terminates the remote process group.
func streamLines(ctx context.Context, client *xssh.Client, command string, onLine func(string)) error {
	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("open SSH channel: %w", err)
	}
	defer func() { _ = session.Close() }()

	stdout, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("read command output: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return fmt.Errorf("read command errors: %w", err)
	}
	if err := session.Start(command); err != nil {
		return fmt.Errorf("start command: %w", err)
	}

	var readers sync.WaitGroup
	read := func(reader io.Reader) {
		defer readers.Done()
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			if ctx.Err() != nil {
				return
			}
			onLine(scanner.Text())
		}
	}
	readers.Add(2)
	go read(stdout)
	go read(stderr)

	done := make(chan error, 1)
	go func() { done <- session.Wait() }()

	select {
	case <-ctx.Done():
		_ = session.Close()
		readers.Wait()
		<-done
		return ctx.Err()
	case err := <-done:
		readers.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			var exitErr *xssh.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitStatus() == 1 && strings.Contains(command, "grep -") {
				// grep exits 1 when nothing matched; that is an empty result, not a failure.
				return nil
			}
			return err
		}
		return nil
	}
}

type ServiceUnit struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

func listServices(ctx context.Context, client *xssh.Client) ([]ServiceUnit, error) {
	output, err := runCommand(ctx, client, "sudo -n systemctl list-units --type=service --all --plain --no-pager --no-legend", 2*1024*1024)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		detail := strings.TrimSpace(output)
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("systemctl list-units failed: %s", detail)
	}
	services := make([]ServiceUnit, 0, 64)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 4 {
			continue
		}
		description := strings.Join(fields[4:], " ")
		services = append(services, ServiceUnit{
			Unit:        fields[0],
			Load:        fields[1],
			Active:      fields[2],
			Sub:         fields[3],
			Description: description,
		})
	}
	return services, nil
}

var serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_@:.-]+$`)
var journalFormatWhitelist = map[string]bool{
	"short":         true,
	"short-iso":     true,
	"short-precise": true,
	"cat":           true,
	"json":          true,
}
var interfacePattern = regexp.MustCompile(`^[A-Za-z0-9_.:@-]*$`)

func validServiceName(unit string) bool {
	return unit != "" && len(unit) <= 256 && serviceNamePattern.MatchString(unit)
}

func clampLines(lines int) int {
	if lines <= 0 {
		return 100
	}
	if lines > MaxRequestLines {
		return MaxRequestLines
	}
	return lines
}

func serviceLogsCommand(unit, format string, lines int, follow bool) (string, error) {
	if !validServiceName(unit) {
		return "", fmt.Errorf("invalid service name")
	}
	if !journalFormatWhitelist[format] {
		format = "short-iso"
	}
	lines = clampLines(lines)
	parts := []string{"sudo", "-n", "journalctl", "-u", shellQuote(unit), "-n", fmt.Sprintf("%d", lines), "--no-pager", "-o", shellQuote(format)}
	if follow {
		parts = append(parts, "-f")
	}
	return strings.Join(parts, " ") + " 2>&1", nil
}

type ToolRequest struct {
	Tool        string `json:"tool"`
	Path        string `json:"path"`
	Pattern     string `json:"pattern"`
	Interface   string `json:"interface"`
	Filter      string `json:"filter"`
	Lines       int    `json:"lines"`
	MaxPackets  int    `json:"maxPackets"`
	Follow      bool   `json:"follow"`
	IgnoreCase  bool   `json:"ignoreCase"`
	FixedString bool   `json:"fixedString"`
	UseSudo     bool   `json:"useSudo"`
}

func buildToolCommand(request ToolRequest) (string, error) {
	switch request.Tool {
	case "tcpdump":
		if !interfacePattern.MatchString(request.Interface) {
			return "", fmt.Errorf("invalid network interface name")
		}
		packets := request.MaxPackets
		if packets <= 0 {
			packets = 100
		}
		if packets > 100000 {
			packets = 100000
		}
		parts := []string{}
		if request.UseSudo {
			parts = append(parts, "sudo", "-n")
		}
		parts = append(parts, "tcpdump", "-nn", "-l", "-c", fmt.Sprintf("%d", packets))
		if request.Interface != "" {
			parts = append(parts, "-i", shellQuote(request.Interface))
		}
		if strings.TrimSpace(request.Filter) != "" {
			parts = append(parts, shellQuote(request.Filter))
		}
		return strings.Join(parts, " "), nil
	case "tail":
		path := strings.TrimSpace(request.Path)
		if !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
			return "", fmt.Errorf("path must be an absolute path")
		}
		lines := clampLines(request.Lines)
		parts := []string{"tail", "-n", fmt.Sprintf("%d", lines)}
		if request.Follow {
			parts = append(parts, "-f")
		}
		parts = append(parts, shellQuote(path))
		return strings.Join(parts, " "), nil
	case "grep":
		path := strings.TrimSpace(request.Path)
		if !strings.HasPrefix(path, "/") || strings.ContainsRune(path, 0) {
			return "", fmt.Errorf("path must be an absolute path")
		}
		if request.Pattern == "" {
			return "", fmt.Errorf("pattern is required")
		}
		lines := clampLines(request.Lines)
		parts := []string{"grep", "-n", "-m", fmt.Sprintf("%d", lines)}
		if request.IgnoreCase {
			parts = append(parts, "-i")
		}
		if request.FixedString {
			parts = append(parts, "-F")
		} else {
			parts = append(parts, "-E")
		}
		parts = append(parts, "--", shellQuote(request.Pattern), shellQuote(path), "; true")
		return strings.Join(parts, " "), nil
	default:
		return "", fmt.Errorf("unsupported monitor tool %q", request.Tool)
	}
}

type CoreProcess struct {
	PID    int     `json:"pid"`
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
	Name   string  `json:"name"`
}

// listCoreProcesses runs ps only on demand, when a core is clicked on the Details page. No data is
// collected in the background: the command output is parsed, limited and returned to the single
// selected core view.
func listCoreProcesses(ctx context.Context, client *xssh.Client, core int) ([]CoreProcess, error) {
	output, err := runCoreProcessesCommand(ctx, client)
	if err != nil {
		return nil, err
	}
	return parseCoreProcesses(output, core), nil
}

func listProcessesByCore(ctx context.Context, client *xssh.Client, cores int) ([]CoreProcessGroup, error) {
	output, err := runCoreProcessesCommand(ctx, client)
	if err != nil {
		return nil, err
	}
	return parseCoreProcessGroups(output, cores), nil
}

func runCoreProcessesCommand(ctx context.Context, client *xssh.Client) (string, error) {
	output, err := runCommand(ctx, client, "LC_ALL=C ps -eo pid=,psr=,pcpu=,pmem=,args=", 8*1024*1024)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		detail := strings.TrimSpace(output)
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("ps failed: %s", detail)
	}
	return output, nil
}

func parseCoreProcesses(output string, core int) []CoreProcess {
	grouped := parseCoreProcessOutput(output)
	processes := grouped[core]
	sortCoreProcesses(processes)
	if len(processes) > 200 {
		processes = processes[:200]
	}
	if processes == nil {
		return []CoreProcess{}
	}
	return processes
}

func parseCoreProcessGroups(output string, cores int) []CoreProcessGroup {
	grouped := parseCoreProcessOutput(output)
	if cores > 0 {
		for core := 0; core < cores; core++ {
			if _, exists := grouped[core]; !exists {
				grouped[core] = []CoreProcess{}
			}
		}
	}
	coreNumbers := make([]int, 0, len(grouped))
	for core := range grouped {
		coreNumbers = append(coreNumbers, core)
	}
	sort.Ints(coreNumbers)
	groups := make([]CoreProcessGroup, 0, len(coreNumbers))
	for _, core := range coreNumbers {
		processes := grouped[core]
		sortCoreProcesses(processes)
		if len(processes) > 200 {
			processes = processes[:200]
		}
		if processes == nil {
			processes = []CoreProcess{}
		}
		groups = append(groups, CoreProcessGroup{
			Core:      core,
			Name:      fmt.Sprintf("cpu%d", core),
			Processes: processes,
		})
	}
	return groups
}

func parseCoreProcessOutput(output string) map[int][]CoreProcess {
	grouped := make(map[int][]CoreProcess)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 5 {
			continue
		}
		psr, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		grouped[psr] = append(grouped[psr], CoreProcess{
			PID:    pid,
			CPU:    parseFloat(fields[2]),
			Memory: parseFloat(fields[3]),
			Name:   strings.Join(fields[4:], " "),
		})
	}
	return grouped
}

func sortCoreProcesses(processes []CoreProcess) {
	sort.SliceStable(processes, func(i, j int) bool {
		if processes[i].CPU == processes[j].CPU {
			return processes[i].PID < processes[j].PID
		}
		return processes[i].CPU > processes[j].CPU
	})
}
