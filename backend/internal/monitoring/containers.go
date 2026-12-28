package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"
)

const containerPollInterval = 3 * time.Second

// ContainerRuntime describes the usable container runtime on the monitored server. Commands are
// built only from fixed binaries and validated identifiers, never from arbitrary user input.
type ContainerRuntime struct {
	Kind           string `json:"kind"`
	Version        string `json:"version"`
	UseSudo        bool   `json:"useSudo"`
	Command        string `json:"-"`
	ComposeCommand string `json:"-"`
	ComposeVersion string `json:"composeVersion"`
	SwarmState     string `json:"swarmState"`
	SwarmManager   bool   `json:"swarmManager"`
}

func (r ContainerRuntime) available() bool { return r.Kind != "" }

func (r ContainerRuntime) displayName() string {
	switch r.Kind {
	case "docker":
		return "Docker"
	case "podman":
		return "Podman"
	default:
		return ""
	}
}

func (r ContainerRuntime) summary() string {
	if !r.available() {
		return "Docker/Podman не найдены"
	}
	parts := []string{r.displayName()}
	if r.Version != "" {
		parts = append(parts, r.Version)
	}
	if r.UseSudo {
		parts = append(parts, "sudo -n")
	}
	if r.ComposeVersion != "" {
		parts = append(parts, "Compose "+r.ComposeVersion)
	}
	if r.Kind == "docker" {
		switch r.SwarmState {
		case "active":
			if r.SwarmManager {
				parts = append(parts, "Swarm active (manager)")
			} else {
				parts = append(parts, "Swarm active (worker)")
			}
		case "pending":
			parts = append(parts, "Swarm pending")
		default:
			parts = append(parts, "Swarm inactive")
		}
	}
	return strings.Join(parts, " · ")
}

type Container struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Image            string            `json:"image"`
	Command          string            `json:"command,omitempty"`
	State            string            `json:"state"`
	Status           string            `json:"status"`
	Health           string            `json:"health,omitempty"`
	Ports            string            `json:"ports,omitempty"`
	RunningFor       string            `json:"runningFor,omitempty"`
	Labels           map[string]string `json:"-"`
	ComposeProject   string            `json:"composeProject,omitempty"`
	ComposeService   string            `json:"composeService,omitempty"`
	SwarmService     string            `json:"swarmService,omitempty"`
	SwarmTask        string            `json:"swarmTask,omitempty"`
	HasInspect       bool              `json:"hasInspect,omitempty"`
	StartedAt        string            `json:"startedAt,omitempty"`
	FinishedAt       string            `json:"finishedAt,omitempty"`
	RestartCount     float64           `json:"restartCount,omitempty"`
	RestartPolicy    string            `json:"restartPolicy,omitempty"`
	HasStats         bool              `json:"hasStats"`
	CPU              float64           `json:"cpu"`
	MemBytes         float64           `json:"memBytes"`
	MemLimit         float64           `json:"memLimit"`
	MemPercent       float64           `json:"memPercent"`
	NetRxPerSec      float64           `json:"netRxPerSec"`
	NetTxPerSec      float64           `json:"netTxPerSec"`
	NetRxTotal       float64           `json:"netRxTotal"`
	NetTxTotal       float64           `json:"netTxTotal"`
	BlockReadPerSec  float64           `json:"blockReadPerSec"`
	BlockWritePerSec float64           `json:"blockWritePerSec"`
	BlockReadTotal   float64           `json:"blockReadTotal"`
	BlockWriteTotal  float64           `json:"blockWriteTotal"`
	PIDs             float64           `json:"pids"`
}

type ContainerSample struct {
	Timestamp        int64   `json:"timestamp"`
	CPU              float64 `json:"cpu"`
	MemBytes         float64 `json:"memBytes"`
	MemPercent       float64 `json:"memPercent"`
	NetRxPerSec      float64 `json:"netRxPerSec"`
	NetTxPerSec      float64 `json:"netTxPerSec"`
	BlockReadPerSec  float64 `json:"blockReadPerSec"`
	BlockWritePerSec float64 `json:"blockWritePerSec"`
}

type ComposeService struct {
	Name    string `json:"name"`
	Total   int    `json:"total"`
	Running int    `json:"running"`
}

type ComposeProject struct {
	Name        string           `json:"name"`
	Status      string           `json:"status,omitempty"`
	ConfigFiles string           `json:"configFiles,omitempty"`
	Services    []ComposeService `json:"services,omitempty"`
	Total       int              `json:"total"`
	Running     int              `json:"running"`
}

type SwarmService struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Mode     string `json:"mode,omitempty"`
	Replicas string `json:"replicas,omitempty"`
	Image    string `json:"image,omitempty"`
	Ports    string `json:"ports,omitempty"`
}

type SwarmNode struct {
	ID            string `json:"id,omitempty"`
	Hostname      string `json:"hostname"`
	Status        string `json:"status,omitempty"`
	Availability  string `json:"availability,omitempty"`
	ManagerStatus string `json:"managerStatus,omitempty"`
	EngineVersion string `json:"engineVersion,omitempty"`
}

type SwarmStack struct {
	Name         string `json:"name"`
	Services     string `json:"services,omitempty"`
	Orchestrator string `json:"orchestrator,omitempty"`
}

type ContainerDetails struct {
	ID            string   `json:"id"`
	Status        string   `json:"status,omitempty"`
	Running       bool     `json:"running"`
	Paused        bool     `json:"paused"`
	Restarting    bool     `json:"restarting"`
	OOMKilled     bool     `json:"oomKilled"`
	Dead          bool     `json:"dead"`
	PID           float64  `json:"pid,omitempty"`
	ExitCode      float64  `json:"exitCode"`
	StartedAt     string   `json:"startedAt,omitempty"`
	FinishedAt    string   `json:"finishedAt,omitempty"`
	Created       string   `json:"created,omitempty"`
	RestartCount  float64  `json:"restartCount"`
	RestartPolicy string   `json:"restartPolicy,omitempty"`
	Health        string   `json:"health,omitempty"`
	Image         string   `json:"image,omitempty"`
	Mounts        int      `json:"mounts,omitempty"`
	Networks      []string `json:"networks,omitempty"`
}

type containerSnapshot struct {
	Containers      []Container
	Compose         []ComposeProject
	SwarmServices   []SwarmService
	SwarmNodes      []SwarmNode
	SwarmStacks     []SwarmStack
	SelectedDetails ContainerDetails
}

type containerStat struct {
	CPU        float64
	MemBytes   float64
	MemLimit   float64
	MemPercent float64
	NetRx      float64
	NetTx      float64
	BlockRead  float64
	BlockWrite float64
	PIDs       float64
}

type containerCounters struct {
	at        time.Time
	rx        float64
	tx        float64
	blockRead float64
	blockWr   float64
	valid     bool
}

var containerIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func runtimePrefix(command string, useSudo bool) string {
	if useSudo {
		return "sudo -n " + command
	}
	return command
}

func firstOutputLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return ""
}

func runContainerProbe(ctx context.Context, client *xssh.Client, command string) (string, error) {
	output, err := runCommand(ctx, client, command, 2*1024*1024)
	return strings.TrimSpace(output), err
}

func commandExistsOnServer(ctx context.Context, client *xssh.Client, binary string) bool {
	output, err := runCommand(ctx, client, "command -v "+binary+" 2>/dev/null", 4096)
	return err == nil && strings.TrimSpace(output) != ""
}

func detectDockerRuntime(ctx context.Context, client *xssh.Client) (ContainerRuntime, string, bool) {
	if !commandExistsOnServer(ctx, client, "docker") {
		return ContainerRuntime{}, "", false
	}
	versionOutput, err := runContainerProbe(ctx, client, "docker version --format '{{.Server.Version}}'")
	useSudo := false
	if err != nil || firstOutputLine(versionOutput) == "" {
		sudoOutput, sudoErr := runContainerProbe(ctx, client, "sudo -n docker version --format '{{.Server.Version}}'")
		if sudoErr == nil && firstOutputLine(sudoOutput) != "" {
			versionOutput = sudoOutput
			useSudo = true
		} else {
			detail := firstOutputLine(sudoOutput)
			if detail == "" {
				detail = firstOutputLine(versionOutput)
			}
			if detail == "" && err != nil {
				detail = err.Error()
			}
			if detail == "" && sudoErr != nil {
				detail = sudoErr.Error()
			}
			return ContainerRuntime{}, "docker: " + truncateText(detail, 300), false
		}
	}
	runtime := ContainerRuntime{
		Kind:    "docker",
		Version: firstOutputLine(versionOutput),
		UseSudo: useSudo,
		Command: runtimePrefix("docker", useSudo),
	}
	runtime.ComposeCommand, runtime.ComposeVersion = detectComposeCommand(ctx, client, []string{
		runtime.Command + " compose",
		runtimePrefix("docker-compose", useSudo),
		"docker compose",
		"docker-compose",
	})
	runtime.SwarmState, runtime.SwarmManager = detectSwarmState(ctx, client, runtime.Command)
	return runtime, "", true
}

func parsePodmanVersion(output string) string {
	var info map[string]any
	if err := json.Unmarshal([]byte(output), &info); err == nil {
		if version, ok := info["version"].(map[string]any); ok {
			if value, ok := version["Version"].(string); ok && value != "" {
				return value
			}
			if value, ok := version["version"].(string); ok && value != "" {
				return value
			}
		}
		if value, ok := info["Version"].(string); ok && value != "" {
			return value
		}
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Version:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "Version:"))
		}
	}
	return firstOutputLine(output)
}

func detectPodmanRuntime(ctx context.Context, client *xssh.Client) (ContainerRuntime, string, bool) {
	if !commandExistsOnServer(ctx, client, "podman") {
		return ContainerRuntime{}, "", false
	}
	infoOutput, err := runContainerProbe(ctx, client, "podman info --format json")
	useSudo := false
	if err != nil || !json.Valid([]byte(infoOutput)) {
		sudoOutput, sudoErr := runContainerProbe(ctx, client, "sudo -n podman info --format json")
		if sudoErr == nil && json.Valid([]byte(sudoOutput)) {
			infoOutput = sudoOutput
			useSudo = true
		} else {
			detail := firstOutputLine(sudoOutput)
			if detail == "" {
				detail = firstOutputLine(infoOutput)
			}
			if detail == "" && err != nil {
				detail = err.Error()
			}
			if detail == "" && sudoErr != nil {
				detail = sudoErr.Error()
			}
			return ContainerRuntime{}, "podman: " + truncateText(detail, 300), false
		}
	}
	runtime := ContainerRuntime{
		Kind:    "podman",
		Version: parsePodmanVersion(infoOutput),
		UseSudo: useSudo,
		Command: runtimePrefix("podman", useSudo),
	}
	runtime.ComposeCommand, runtime.ComposeVersion = detectComposeCommand(ctx, client, []string{
		runtime.Command + " compose",
		runtimePrefix("podman-compose", useSudo),
		"podman compose",
		"podman-compose",
	})
	return runtime, "", true
}

func cleanComposeVersion(output string) string {
	line := firstOutputLine(output)
	line = strings.TrimSpace(strings.TrimPrefix(line, "Docker Compose version"))
	line = strings.TrimSpace(strings.TrimPrefix(line, "podman-compose version"))
	line = strings.TrimSpace(strings.TrimPrefix(line, "version"))
	return strings.TrimSpace(strings.TrimPrefix(line, ":"))
}

func detectComposeCommand(ctx context.Context, client *xssh.Client, candidates []string) (string, string) {
	seen := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || seen[candidate] {
			continue
		}
		seen[candidate] = true
		for _, args := range []string{" version --short", " version"} {
			output, err := runContainerProbe(ctx, client, candidate+args)
			if err != nil {
				continue
			}
			version := cleanComposeVersion(output)
			if version != "" && !strings.Contains(strings.ToLower(version), "unknown") {
				return candidate, truncateText(version, 80)
			}
		}
	}
	return "", ""
}

func detectSwarmState(ctx context.Context, client *xssh.Client, command string) (string, bool) {
	output, err := runContainerProbe(ctx, client, command+" info --format '{{json .Swarm}}'")
	if err != nil {
		return "", false
	}
	var swarm map[string]any
	if err := json.Unmarshal([]byte(firstOutputLine(output)), &swarm); err != nil {
		return "", false
	}
	state := strings.ToLower(valueString(swarm["LocalNodeState"]))
	manager := false
	switch value := swarm["ControlAvailable"].(type) {
	case bool:
		manager = value
	case string:
		manager = strings.EqualFold(value, "true")
	}
	return state, state == "active" && manager
}

func detectContainerRuntime(ctx context.Context, client *xssh.Client) (ContainerRuntime, string) {
	var notes []string
	if runtime, note, ok := detectDockerRuntime(ctx, client); ok {
		return runtime, ""
	} else if note != "" {
		notes = append(notes, note)
	}
	if runtime, note, ok := detectPodmanRuntime(ctx, client); ok {
		return runtime, ""
	} else if note != "" {
		notes = append(notes, note)
	}
	if len(notes) == 0 {
		return ContainerRuntime{}, "Docker и Podman не найдены на сервере"
	}
	return ContainerRuntime{}, strings.Join(notes, "; ")
}

func truncateText(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if limit > 0 && len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return value
}

func containerPollCommand(runtime ContainerRuntime, inspectIDs ...string) string {
	var b strings.Builder
	appendSection := func(marker, command string) {
		fmt.Fprintf(&b, "printf '\\n%s\\n'\n", marker)
		if strings.TrimSpace(command) != "" {
			fmt.Fprintf(&b, "%s 2>/dev/null || true\n", command)
		}
	}
	if runtime.Kind == "podman" {
		appendSection("__SECTION_LIST__", runtime.Command+" ps -a --no-trunc --format json")
		appendSection("__SECTION_STATS__", runtime.Command+" stats --no-stream --format json")
	} else {
		appendSection("__SECTION_LIST__", runtime.Command+" ps -a --no-trunc --format '{{json .}}'")
		appendSection("__SECTION_STATS__", runtime.Command+" stats --no-stream --no-trunc --format '{{json .}}'")
	}
	if runtime.ComposeCommand != "" {
		appendSection("__SECTION_COMPOSE__", runtime.ComposeCommand+" ls --all --format json")
	} else {
		appendSection("__SECTION_COMPOSE__", "")
	}
	if runtime.Kind == "docker" && runtime.SwarmState == "active" && runtime.SwarmManager {
		appendSection("__SECTION_SERVICES__", runtime.Command+" service ls --format '{{json .}}'")
		appendSection("__SECTION_NODES__", runtime.Command+" node ls --format '{{json .}}'")
		appendSection("__SECTION_STACKS__", runtime.Command+" stack ls --format '{{json .}}'")
	} else {
		appendSection("__SECTION_SERVICES__", "")
		appendSection("__SECTION_NODES__", "")
		appendSection("__SECTION_STACKS__", "")
	}
	inspectAllFormat := "'{{.Id}}|{{.State.StartedAt}}|{{.State.FinishedAt}}|{{.RestartCount}}|{{.State.Status}}|{{.HostConfig.RestartPolicy.Name}}'"
	appendSection("__SECTION_INSPECT_ALL__", runtime.Command+" inspect --format "+inspectAllFormat+" $("+runtime.Command+" ps -aq --no-trunc)")
	inspectCommand := ""
	if len(inspectIDs) > 0 && containerIDPattern.MatchString(inspectIDs[0]) {
		inspectCommand = runtime.Command + " inspect " + shellQuote(inspectIDs[0])
	}
	appendSection("__SECTION_INSPECT__", inspectCommand)
	return b.String()
}

func splitContainerSections(output string) map[string]string {
	sections := make(map[string]string)
	current := ""
	var b strings.Builder
	flush := func() {
		if current != "" {
			sections[current] = strings.TrimRight(b.String(), "\n")
		}
		b.Reset()
	}
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "__SECTION_LIST__", "__SECTION_STATS__", "__SECTION_COMPOSE__", "__SECTION_SERVICES__", "__SECTION_NODES__", "__SECTION_STACKS__", "__SECTION_INSPECT_ALL__", "__SECTION_INSPECT__":
			flush()
			current = trimmed
			continue
		}
		if current != "" {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	flush()
	return sections
}

func normalizeJSONKey(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeJSONObject(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw))
	for key, value := range raw {
		out[normalizeJSONKey(key)] = value
	}
	return out
}

func decodeJSONObjects(output string) []map[string]any {
	output = strings.TrimSpace(output)
	if output == "" {
		return nil
	}
	if strings.HasPrefix(output, "[") {
		var raw []map[string]any
		if err := json.Unmarshal([]byte(output), &raw); err == nil {
			return raw
		}
	}
	decoder := json.NewDecoder(strings.NewReader(output))
	var result []map[string]any
	for {
		var item map[string]any
		if err := decoder.Decode(&item); err != nil {
			break
		}
		if item != nil {
			result = append(result, item)
		}
	}
	return result
}

func valueString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := valueString(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, ", ")
	case []string:
		return strings.Join(typed, ", ")
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case bool:
		return strconv.FormatBool(typed)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(typed))
	}
}

func valueFloat(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case float32:
		return float64(typed)
	case int:
		return float64(typed)
	case int64:
		return float64(typed)
	case json.Number:
		number, _ := typed.Float64()
		return number
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err == nil {
			return number
		}
	}
	return 0
}

func parsePercent(value string) float64 {
	value = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "%"))
	if value == "" || value == "--" || strings.EqualFold(value, "N/A") {
		return 0
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return number
}

func parseByteSize(value string) float64 {
	value = strings.TrimSpace(value)
	if value == "" || value == "--" || strings.EqualFold(value, "N/A") {
		return -1
	}
	compact := strings.ReplaceAll(value, " ", "")
	numberEnd := 0
	for numberEnd < len(compact) {
		c := compact[numberEnd]
		if (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' {
			numberEnd++
			continue
		}
		break
	}
	if numberEnd == 0 {
		return -1
	}
	number, err := strconv.ParseFloat(compact[:numberEnd], 64)
	if err != nil {
		return -1
	}
	unit := strings.ToLower(compact[numberEnd:])
	multipliers := map[string]float64{
		"": 1, "b": 1,
		"kb": 1000, "kib": 1024, "k": 1024,
		"mb": 1000 * 1000, "mib": 1024 * 1024, "m": 1024 * 1024,
		"gb": 1000 * 1000 * 1000, "gib": 1024 * 1024 * 1024, "g": 1024 * 1024 * 1024,
		"tb": 1e12, "tib": 1024 * 1024 * 1024 * 1024,
		"pb": 1e15, "pib": 1024 * 1024 * 1024 * 1024 * 1024,
	}
	multiplier, ok := multipliers[unit]
	if !ok {
		return -1
	}
	return number * multiplier
}

func parseSizePair(value string) (float64, float64) {
	parts := strings.SplitN(value, "/", 2)
	if len(parts) != 2 {
		return parseByteSize(value), -1
	}
	return parseByteSize(parts[0]), parseByteSize(parts[1])
}

func parseLabels(value any) map[string]string {
	labels := make(map[string]string)
	switch typed := value.(type) {
	case string:
		for _, item := range strings.Split(typed, ",") {
			key, val, ok := strings.Cut(strings.TrimSpace(item), "=")
			if ok && strings.TrimSpace(key) != "" {
				labels[strings.TrimSpace(key)] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for key, raw := range typed {
			labels[key] = valueString(raw)
		}
	case map[string]string:
		for key, raw := range typed {
			labels[key] = raw
		}
	}
	return labels
}

func labelValue(labels map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(labels[key]); value != "" {
			return value
		}
	}
	return ""
}

func detectHealth(status, state string) string {
	lower := strings.ToLower(status)
	switch {
	case strings.Contains(lower, "unhealthy"):
		return "unhealthy"
	case strings.Contains(lower, "health: starting"):
		return "starting"
	case strings.Contains(lower, "(healthy)"):
		return "healthy"
	}
	return ""
}

func parseContainerMap(raw map[string]any) (Container, bool) {
	m := normalizeJSONObject(raw)
	id := valueString(m["id"])
	if id == "" {
		id = valueString(m["containerid"])
	}
	if id == "" {
		return Container{}, false
	}
	name := valueString(m["names"])
	if name == "" {
		name = valueString(m["name"])
	}
	if comma := strings.Index(name, ","); comma >= 0 {
		name = name[:comma]
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" {
		name = id
		if len(name) > 12 {
			name = name[:12]
		}
	}
	state := strings.ToLower(valueString(m["state"]))
	status := valueString(m["status"])
	if state == "" {
		switch {
		case strings.HasPrefix(strings.ToLower(status), "up"):
			state = "running"
		case strings.HasPrefix(strings.ToLower(status), "exited"):
			state = "exited"
		}
	}
	health := strings.ToLower(valueString(m["healthstatus"]))
	if health == "" {
		health = detectHealth(status, state)
	}
	labels := parseLabels(m["labels"])
	container := Container{
		ID:             id,
		Name:           name,
		Image:          valueString(m["image"]),
		Command:        valueString(m["command"]),
		State:          state,
		Status:         status,
		Health:         health,
		Ports:          valueString(m["ports"]),
		RunningFor:     valueString(m["runningfor"]),
		Labels:         labels,
		ComposeProject: labelValue(labels, "com.docker.compose.project", "io.podman.compose.project"),
		ComposeService: labelValue(labels, "com.docker.compose.service", "io.podman.compose.service"),
		SwarmService:   labelValue(labels, "com.docker.swarm.service.name"),
		SwarmTask:      labelValue(labels, "com.docker.swarm.task.name"),
	}
	if container.RunningFor == "" {
		container.RunningFor = valueString(m["created"])
	}
	return container, true
}

func parseContainersSection(runtime ContainerRuntime, output string) []Container {
	objects := decodeJSONObjects(output)
	containers := make([]Container, 0, len(objects))
	for _, object := range objects {
		if container, ok := parseContainerMap(object); ok {
			containers = append(containers, container)
		}
	}
	sort.SliceStable(containers, func(i, j int) bool {
		runningI := containers[i].State == "running"
		runningJ := containers[j].State == "running"
		if runningI != runningJ {
			return runningI
		}
		return strings.ToLower(containers[i].Name) < strings.ToLower(containers[j].Name)
	})
	return containers
}

func firstMapValue(m map[string]any, keys ...string) any {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			return value
		}
	}
	return nil
}

func parseContainerStatMap(raw map[string]any) containerStat {
	m := normalizeJSONObject(raw)
	stat := containerStat{}
	cpuValue := firstMapValue(m, "cpuperc", "cpupercent", "cpu")
	if text := valueString(cpuValue); strings.Contains(text, "%") {
		stat.CPU = parsePercent(text)
	} else {
		stat.CPU = valueFloat(cpuValue)
	}
	memUsage := firstMapValue(m, "memusage", "mem_usage")
	if text, ok := memUsage.(string); ok && strings.Contains(text, "/") {
		stat.MemBytes, stat.MemLimit = parseSizePair(text)
	} else {
		stat.MemBytes = valueFloat(memUsage)
		stat.MemLimit = valueFloat(firstMapValue(m, "memlimit", "mem_limit"))
	}
	stat.MemPercent = parsePercent(valueString(firstMapValue(m, "memperc", "mempercent", "mem_percent")))
	if stat.MemPercent == 0 && stat.MemLimit > 0 && stat.MemBytes > 0 {
		stat.MemPercent = stat.MemBytes / stat.MemLimit * 100
	}
	netIO := valueString(m["netio"])
	if strings.Contains(netIO, "/") {
		stat.NetRx, stat.NetTx = parseSizePair(netIO)
	} else {
		stat.NetRx = valueFloat(firstMapValue(m, "netinput", "netin", "netrx"))
		stat.NetTx = valueFloat(firstMapValue(m, "netoutput", "netout", "nettx"))
	}
	blockIO := valueString(m["blockio"])
	if strings.Contains(blockIO, "/") {
		stat.BlockRead, stat.BlockWrite = parseSizePair(blockIO)
	} else {
		stat.BlockRead = valueFloat(firstMapValue(m, "blockinput", "blockread"))
		stat.BlockWrite = valueFloat(firstMapValue(m, "blockoutput", "blockwrite"))
	}
	stat.PIDs = valueFloat(m["pids"])
	return stat
}

func parseContainerStatsSection(output string) map[string]containerStat {
	stats := make(map[string]containerStat)
	for _, raw := range decodeJSONObjects(output) {
		m := normalizeJSONObject(raw)
		stat := parseContainerStatMap(raw)
		keys := []string{
			valueString(firstMapValue(m, "id", "containerid")),
			valueString(m["container"]),
			valueString(m["name"]),
		}
		for _, key := range keys {
			key = strings.TrimPrefix(strings.TrimSpace(key), "/")
			if key == "" {
				continue
			}
			stats[key] = stat
			if len(key) > 12 && !strings.HasPrefix(key, "/") {
				stats[key[:12]] = stat
			}
		}
	}
	return stats
}

func lookupContainerStat(stats map[string]containerStat, container Container) (containerStat, bool) {
	candidates := []string{container.ID, container.Name}
	if len(container.ID) > 12 {
		candidates = append(candidates, container.ID[:12])
	}
	for _, candidate := range candidates {
		if stat, ok := stats[strings.TrimSpace(candidate)]; ok {
			return stat, true
		}
	}
	return containerStat{}, false
}

func parseComposeProjectsSection(output string) []ComposeProject {
	projects := make([]ComposeProject, 0)
	for _, raw := range decodeJSONObjects(output) {
		m := normalizeJSONObject(raw)
		name := valueString(m["name"])
		if name == "" {
			continue
		}
		projects = append(projects, ComposeProject{
			Name:        name,
			Status:      valueString(m["status"]),
			ConfigFiles: valueString(firstMapValue(m, "configfiles", "configfile")),
		})
	}
	return projects
}

func mergeComposeProjects(fromCommand []ComposeProject, containers []Container) []ComposeProject {
	byName := make(map[string]*ComposeProject)
	serviceTotals := make(map[string]map[string]*[2]int)
	for _, project := range fromCommand {
		if project.Name == "" {
			continue
		}
		copyProject := project
		byName[project.Name] = &copyProject
	}
	for _, container := range containers {
		if container.ComposeProject == "" {
			continue
		}
		project, ok := byName[container.ComposeProject]
		if !ok {
			project = &ComposeProject{Name: container.ComposeProject}
			byName[container.ComposeProject] = project
		}
		if project.ConfigFiles == "" {
			if files := labelValue(container.Labels, "com.docker.compose.project.config_files", "io.podman.compose.project.config_files"); files != "" {
				project.ConfigFiles = files
			}
		}
		project.Total++
		if container.State == "running" {
			project.Running++
		}
		serviceName := container.ComposeService
		if serviceName == "" {
			serviceName = container.Name
		}
		if serviceTotals[container.ComposeProject] == nil {
			serviceTotals[container.ComposeProject] = make(map[string]*[2]int)
		}
		counts := serviceTotals[container.ComposeProject][serviceName]
		if counts == nil {
			counts = &[2]int{}
			serviceTotals[container.ComposeProject][serviceName] = counts
		}
		counts[0]++
		if container.State == "running" {
			counts[1]++
		}
	}
	result := make([]ComposeProject, 0, len(byName))
	for name, project := range byName {
		services := make([]ComposeService, 0, len(serviceTotals[name]))
		for serviceName, counts := range serviceTotals[name] {
			services = append(services, ComposeService{Name: serviceName, Total: counts[0], Running: counts[1]})
		}
		sort.SliceStable(services, func(i, j int) bool { return services[i].Name < services[j].Name })
		project.Services = services
		if project.Status == "" && project.Total > 0 {
			project.Status = fmt.Sprintf("running(%d/%d)", project.Running, project.Total)
		}
		result = append(result, *project)
	}
	sort.SliceStable(result, func(i, j int) bool {
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result
}

func parseSwarmServicesSection(output string) []SwarmService {
	services := make([]SwarmService, 0)
	for _, raw := range decodeJSONObjects(output) {
		m := normalizeJSONObject(raw)
		name := valueString(m["name"])
		if name == "" {
			continue
		}
		services = append(services, SwarmService{
			ID:       valueString(m["id"]),
			Name:     name,
			Mode:     valueString(m["mode"]),
			Replicas: valueString(m["replicas"]),
			Image:    valueString(m["image"]),
			Ports:    valueString(m["ports"]),
		})
	}
	sort.SliceStable(services, func(i, j int) bool { return services[i].Name < services[j].Name })
	return services
}

func parseSwarmNodesSection(output string) []SwarmNode {
	nodes := make([]SwarmNode, 0)
	for _, raw := range decodeJSONObjects(output) {
		m := normalizeJSONObject(raw)
		hostname := valueString(m["hostname"])
		if hostname == "" {
			hostname = valueString(firstMapValue(m, "name", "id"))
		}
		if hostname == "" {
			continue
		}
		nodes = append(nodes, SwarmNode{
			ID:            valueString(m["id"]),
			Hostname:      hostname,
			Status:        valueString(m["status"]),
			Availability:  valueString(m["availability"]),
			ManagerStatus: valueString(m["managerstatus"]),
			EngineVersion: valueString(m["engineversion"]),
		})
	}
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Hostname < nodes[j].Hostname })
	return nodes
}

func parseSwarmStacksSection(output string) []SwarmStack {
	stacks := make([]SwarmStack, 0)
	for _, raw := range decodeJSONObjects(output) {
		m := normalizeJSONObject(raw)
		name := valueString(m["name"])
		if name == "" {
			continue
		}
		stacks = append(stacks, SwarmStack{
			Name:         name,
			Services:     valueString(m["services"]),
			Orchestrator: valueString(m["orchestrator"]),
		})
	}
	sort.SliceStable(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
	return stacks
}

func nestedJSONMap(value any) map[string]any {
	if raw, ok := value.(map[string]any); ok {
		return normalizeJSONObject(raw)
	}
	return nil
}

func boolValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	}
	return false
}

func parseContainerInspectOutput(output string) ContainerDetails {
	objects := decodeJSONObjects(output)
	if len(objects) == 0 {
		return ContainerDetails{}
	}
	m := normalizeJSONObject(objects[0])
	details := ContainerDetails{ID: valueString(m["id"])}
	state := nestedJSONMap(m["state"])
	if state != nil {
		details.Status = valueString(state["status"])
		details.Running = boolValue(state["running"])
		details.Paused = boolValue(state["paused"])
		details.Restarting = boolValue(state["restarting"])
		details.OOMKilled = boolValue(state["oomkilled"])
		details.Dead = boolValue(state["dead"])
		details.PID = valueFloat(state["pid"])
		details.ExitCode = valueFloat(state["exitcode"])
		details.StartedAt = valueString(state["startedat"])
		details.FinishedAt = valueString(state["finishedat"])
		if health := nestedJSONMap(state["health"]); health != nil {
			details.Health = strings.ToLower(valueString(health["status"]))
		}
	}
	details.Created = valueString(m["created"])
	details.RestartCount = valueFloat(m["restartcount"])
	if hostConfig := nestedJSONMap(m["hostconfig"]); hostConfig != nil {
		if policy := nestedJSONMap(hostConfig["restartpolicy"]); policy != nil {
			details.RestartPolicy = valueString(policy["name"])
		}
	}
	if config := nestedJSONMap(m["config"]); config != nil {
		details.Image = valueString(config["image"])
	}
	if details.Image == "" {
		details.Image = valueString(m["image"])
	}
	if mounts, ok := m["mounts"].([]any); ok {
		details.Mounts = len(mounts)
	}
	if networkSettings := nestedJSONMap(m["networksettings"]); networkSettings != nil {
		if networks, ok := networkSettings["networks"].(map[string]any); ok {
			for name := range networks {
				details.Networks = append(details.Networks, name)
			}
			sort.Strings(details.Networks)
		}
	}
	return details
}

func parseContainerInspectAllSection(output string) map[string]ContainerDetails {
	result := make(map[string]ContainerDetails)
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) < 6 {
			continue
		}
		id := strings.TrimSpace(parts[0])
		if id == "" {
			continue
		}
		result[id] = ContainerDetails{
			ID:            id,
			StartedAt:     strings.TrimSpace(parts[1]),
			FinishedAt:    strings.TrimSpace(parts[2]),
			RestartCount:  valueFloat(strings.TrimSpace(parts[3])),
			Status:        strings.TrimSpace(parts[4]),
			RestartPolicy: strings.TrimSpace(parts[5]),
		}
	}
	return result
}

func parseContainerPollOutput(runtime ContainerRuntime, output string) containerSnapshot {
	sections := splitContainerSections(output)
	containers := parseContainersSection(runtime, sections["__SECTION_LIST__"])
	stats := parseContainerStatsSection(sections["__SECTION_STATS__"])
	for index := range containers {
		if stat, ok := lookupContainerStat(stats, containers[index]); ok {
			containers[index].HasStats = true
			containers[index].CPU = stat.CPU
			containers[index].MemBytes = stat.MemBytes
			containers[index].MemLimit = stat.MemLimit
			containers[index].MemPercent = stat.MemPercent
			containers[index].NetRxTotal = stat.NetRx
			containers[index].NetTxTotal = stat.NetTx
			containers[index].BlockReadTotal = stat.BlockRead
			containers[index].BlockWriteTotal = stat.BlockWrite
			containers[index].PIDs = stat.PIDs
		}
	}
	inspectAll := parseContainerInspectAllSection(sections["__SECTION_INSPECT_ALL__"])
	for index := range containers {
		if details, ok := inspectAll[containers[index].ID]; ok {
			containers[index].HasInspect = true
			containers[index].StartedAt = details.StartedAt
			containers[index].FinishedAt = details.FinishedAt
			containers[index].RestartCount = details.RestartCount
			containers[index].RestartPolicy = details.RestartPolicy
		}
	}
	compose := mergeComposeProjects(parseComposeProjectsSection(sections["__SECTION_COMPOSE__"]), containers)
	return containerSnapshot{
		Containers:      containers,
		Compose:         compose,
		SwarmServices:   parseSwarmServicesSection(sections["__SECTION_SERVICES__"]),
		SwarmNodes:      parseSwarmNodesSection(sections["__SECTION_NODES__"]),
		SwarmStacks:     parseSwarmStacksSection(sections["__SECTION_STACKS__"]),
		SelectedDetails: parseContainerInspectOutput(sections["__SECTION_INSPECT__"]),
	}
}

func pollContainerRuntime(ctx context.Context, client *xssh.Client, runtime ContainerRuntime, inspectID string) (containerSnapshot, error) {
	command := containerPollCommand(runtime, inspectID)
	output, err := runCommand(ctx, client, command, 16*1024*1024)
	if err != nil && strings.TrimSpace(output) == "" {
		return containerSnapshot{}, fmt.Errorf("container poll: %w", err)
	}
	return parseContainerPollOutput(runtime, output), nil
}

func containerLogsCommand(runtime ContainerRuntime, containerID string, tail int, follow bool) (string, error) {
	if !runtime.available() {
		return "", fmt.Errorf("container runtime is not available")
	}
	if !containerIDPattern.MatchString(containerID) {
		return "", fmt.Errorf("invalid container id")
	}
	if tail <= 0 {
		tail = 100
	}
	if tail > MaxRequestLines {
		tail = MaxRequestLines
	}
	parts := []string{runtime.Command, "logs", "--tail", strconv.Itoa(tail), "--timestamps"}
	if follow {
		parts = append(parts, "-f")
	}
	parts = append(parts, shellQuote(containerID))
	return strings.Join(parts, " ") + " 2>&1", nil
}
