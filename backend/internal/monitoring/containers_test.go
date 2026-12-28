package monitoring

import (
	"context"
	"errors"
	"image"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestParseDockerContainerPollOutput(t *testing.T) {
	runtime := ContainerRuntime{Kind: "docker", Command: "docker", ComposeCommand: "docker compose", SwarmState: "active", SwarmManager: true}
	output := `__SECTION_LIST__
{"ID":"abcdef1234567890","Names":"web","Image":"nginx:latest","Command":"nginx","State":"running","Status":"Up 2 hours (healthy)","Ports":"0.0.0.0:80->80/tcp","RunningFor":"2 hours","Labels":"com.docker.compose.project=shop,com.docker.compose.service=web,com.docker.swarm.service.name=web-svc"}
{"ID":"fedcba0987654321","Names":"db","Image":"postgres:16","State":"exited","Status":"Exited (0) 1 hour ago","Labels":"com.docker.compose.project=shop,com.docker.compose.service=db"}
__SECTION_STATS__
{"ID":"abcdef1234567890","Name":"web","CPUPerc":"12.50%","MemUsage":"50MiB / 1GiB","MemPerc":"4.88%","NetIO":"1.2kB / 3.4kB","BlockIO":"100kB / 200kB","PIDs":"4"}
__SECTION_INSPECT_ALL__
abcdef1234567890|2026-12-25T05:00:00Z|0001-01-01T00:00:00Z|3|running|unless-stopped
fedcba0987654321|2026-12-24T05:00:00Z|2026-12-24T06:00:00Z|0|exited|no
__SECTION_COMPOSE__
{"Name":"shop","Status":"running(1)","ConfigFiles":"/srv/shop/compose.yml"}
__SECTION_SERVICES__
{"ID":"svc1","Name":"api","Mode":"replicated","Replicas":"2/2","Image":"api:latest","Ports":"80"}
__SECTION_NODES__
{"ID":"node1","Hostname":"node-1","Status":"Ready","Availability":"Active","ManagerStatus":"Leader","EngineVersion":"24.0.7"}
__SECTION_STACKS__
{"Name":"prod","Services":"2","Orchestrator":"swarm"}
`
	snapshot := parseContainerPollOutput(runtime, output)
	if len(snapshot.Containers) != 2 {
		t.Fatalf("expected 2 containers, got %d", len(snapshot.Containers))
	}
	if snapshot.Containers[0].State != "running" || snapshot.Containers[1].State == "running" {
		t.Fatalf("running containers must be sorted before stopped/exited: %+v", snapshot.Containers)
	}
	var web Container
	for _, container := range snapshot.Containers {
		if container.Name == "web" {
			web = container
		}
	}
	if web.Name != "web" || web.State != "running" || web.Health != "healthy" || web.ComposeProject != "shop" || web.ComposeService != "web" || web.SwarmService != "web-svc" {
		t.Fatalf("unexpected container metadata: %+v", web)
	}
	if !web.HasInspect || web.RestartCount != 3 || web.RestartPolicy != "unless-stopped" || web.StartedAt == "" {
		t.Fatalf("unexpected inspect metadata on list container: %+v", web)
	}
	if !web.HasStats || web.CPU != 12.5 || web.PIDs != 4 {
		t.Fatalf("unexpected container stats: %+v", web)
	}
	if web.MemBytes != 50*1024*1024 || web.MemLimit != 1024*1024*1024 || math.Abs(web.MemPercent-4.88) > 0.01 {
		t.Fatalf("unexpected memory stats: %+v", web)
	}
	if web.NetRxTotal != 1200 || web.NetTxTotal != 3400 || web.BlockReadTotal != 100000 || web.BlockWriteTotal != 200000 {
		t.Fatalf("unexpected I/O stats: %+v", web)
	}
	if len(snapshot.Compose) != 1 || snapshot.Compose[0].Name != "shop" || snapshot.Compose[0].Total != 2 || snapshot.Compose[0].Running != 1 || len(snapshot.Compose[0].Services) != 2 {
		t.Fatalf("unexpected compose projects: %+v", snapshot.Compose)
	}
	if snapshot.Compose[0].ConfigFiles != "/srv/shop/compose.yml" || snapshot.Compose[0].Status != "running(1)" {
		t.Fatalf("compose command metadata was not merged: %+v", snapshot.Compose[0])
	}
	if len(snapshot.SwarmServices) != 1 || snapshot.SwarmServices[0].Name != "api" || snapshot.SwarmServices[0].Replicas != "2/2" {
		t.Fatalf("unexpected swarm services: %+v", snapshot.SwarmServices)
	}
	if len(snapshot.SwarmNodes) != 1 || snapshot.SwarmNodes[0].Hostname != "node-1" || snapshot.SwarmNodes[0].ManagerStatus != "Leader" {
		t.Fatalf("unexpected swarm nodes: %+v", snapshot.SwarmNodes)
	}
	if len(snapshot.SwarmStacks) != 1 || snapshot.SwarmStacks[0].Name != "prod" {
		t.Fatalf("unexpected swarm stacks: %+v", snapshot.SwarmStacks)
	}
}

func TestParsePodmanContainerPollOutput(t *testing.T) {
	runtime := ContainerRuntime{Kind: "podman", Command: "podman"}
	output := `__SECTION_LIST__
[{"Id":"pod111111111","Names":["api"],"Image":"alpine","State":"running","Status":"Up 5 minutes","Labels":{"com.docker.compose.project":"p","com.docker.compose.service":"api"}}]
__SECTION_STATS__
[{"id":"pod111111111","name":"api","cpu":"2.5%","mem_usage":"10MiB / 100MiB","mem_percent":"10%","net_input":100,"net_output":200,"block_input":300,"block_output":400,"pids":2}]
`
	snapshot := parseContainerPollOutput(runtime, output)
	if len(snapshot.Containers) != 1 {
		t.Fatalf("expected 1 podman container, got %+v", snapshot.Containers)
	}
	api := snapshot.Containers[0]
	if api.Name != "api" || api.ComposeProject != "p" || api.ComposeService != "api" {
		t.Fatalf("unexpected podman metadata: %+v", api)
	}
	if !api.HasStats || api.CPU != 2.5 || api.MemBytes != 10*1024*1024 || api.NetRxTotal != 100 || api.NetTxTotal != 200 || api.BlockReadTotal != 300 || api.BlockWriteTotal != 400 || api.PIDs != 2 {
		t.Fatalf("unexpected podman stats: %+v", api)
	}
	if len(snapshot.Compose) != 1 || snapshot.Compose[0].Name != "p" || snapshot.Compose[0].Running != 1 {
		t.Fatalf("podman compose project must be derived from labels: %+v", snapshot.Compose)
	}
}

func TestContainerPollCommandsContainSections(t *testing.T) {
	docker := ContainerRuntime{Kind: "docker", Command: "sudo -n docker", ComposeCommand: "sudo -n docker compose", SwarmState: "active", SwarmManager: true}
	command := containerPollCommand(docker)
	for _, needle := range []string{"__SECTION_LIST__", "__SECTION_STATS__", "__SECTION_COMPOSE__", "__SECTION_SERVICES__", "__SECTION_NODES__", "__SECTION_STACKS__", "__SECTION_INSPECT_ALL__", "__SECTION_INSPECT__", "sudo -n docker ps -a", "sudo -n docker stats --no-stream", "sudo -n docker service ls", "sudo -n docker compose ls", "sudo -n docker inspect --format"} {
		if !strings.Contains(command, needle) {
			t.Fatalf("docker poll command missing %q:\n%s", needle, command)
		}
	}
	inspectCommand := containerPollCommand(docker, "abcdef123456")
	if !strings.Contains(inspectCommand, "sudo -n docker inspect 'abcdef123456'") {
		t.Fatalf("poll command must inspect selected container:\n%s", inspectCommand)
	}
	podman := ContainerRuntime{Kind: "podman", Command: "podman"}
	command = containerPollCommand(podman)
	for _, needle := range []string{"podman ps -a --no-trunc --format json", "podman stats --no-stream --format json"} {
		if !strings.Contains(command, needle) {
			t.Fatalf("podman poll command missing %q:\n%s", needle, command)
		}
	}
	if strings.Contains(command, "docker service") {
		t.Fatal("podman must not use docker swarm commands")
	}
}

func TestContainerHistoryComputesRatesAndPrunesRemoved(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	now := time.Now()
	containers := []Container{{ID: "abc", Name: "web", HasStats: true, CPU: 5, MemPercent: 10, NetRxTotal: 1000, NetTxTotal: 2000, BlockReadTotal: 3000, BlockWriteTotal: 4000}}
	m.applyContainerStatsLocked(containers, now)
	if len(m.containerHistory["abc"]) != 1 {
		t.Fatalf("expected first history point, got %d", len(m.containerHistory["abc"]))
	}
	containers[0].CPU = 7
	containers[0].NetRxTotal = 1600
	containers[0].NetTxTotal = 2300
	containers[0].BlockReadTotal = 3600
	containers[0].BlockWriteTotal = 4300
	m.applyContainerStatsLocked(containers, now.Add(3*time.Second))
	got := m.containerHistory["abc"]
	if len(got) != 2 {
		t.Fatalf("expected two history points, got %d", len(got))
	}
	if got[1].CPU != 7 || got[1].NetRxPerSec != 200 || got[1].NetTxPerSec != 100 || got[1].BlockReadPerSec != 200 || got[1].BlockWritePerSec != 100 {
		t.Fatalf("unexpected computed rates: %+v", got[1])
	}
	m.applyContainerStatsLocked(nil, now.Add(6*time.Second))
	if len(m.containerHistory) != 0 || len(m.containerPrevCounters) != 0 {
		t.Fatal("history for removed containers must be pruned")
	}
	for index := 0; index < containerHistoryLimit+5; index++ {
		containers = []Container{{ID: "abc", Name: "web", HasStats: true, CPU: float64(index), MemPercent: 10}}
		m.applyContainerStatsLocked(containers, now.Add(time.Duration(9+index*3)*time.Second))
	}
	if len(m.containerHistory["abc"]) != containerHistoryLimit {
		t.Fatalf("container history must stay capped at %d, got %d", containerHistoryLimit, len(m.containerHistory["abc"]))
	}
	if last := m.containerHistory["abc"][containerHistoryLimit-1]; last.CPU != float64(containerHistoryLimit+4) {
		t.Fatalf("container history tail is wrong: %+v", last)
	}
}

func TestContainerLogsCommandValidatesID(t *testing.T) {
	runtime := ContainerRuntime{Kind: "docker", Command: "sudo -n docker"}
	command, err := containerLogsCommand(runtime, "abcdef123456", 100, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"sudo -n docker logs", "--tail 100", "--timestamps", "-f", "'abcdef123456'", "2>&1"} {
		if !strings.Contains(command, needle) {
			t.Fatalf("log command missing %q: %s", needle, command)
		}
	}
	if _, err := containerLogsCommand(runtime, "abc; rm -rf /", 100, false); err == nil {
		t.Fatal("shell-unsafe container id must be rejected")
	}
	if _, err := containerLogsCommand(ContainerRuntime{}, "abc", 100, false); err == nil {
		t.Fatal("missing runtime must be rejected")
	}
}

func TestContainerHelperParsers(t *testing.T) {
	if version := parsePodmanVersion(`{"version":{"Version":"4.9.3"}}`); version != "4.9.3" {
		t.Fatalf("unexpected podman version: %q", version)
	}
	if got := cleanComposeVersion("Docker Compose version v2.24.6\n"); got != "v2.24.6" {
		t.Fatalf("unexpected compose version: %q", got)
	}
	if got := parseByteSize("1.5GiB"); got != 1.5*1024*1024*1024 {
		t.Fatalf("unexpected byte size: %v", got)
	}
	if got := parsePercent("12.5%"); got != 12.5 {
		t.Fatalf("unexpected percent: %v", got)
	}
}

func TestParseContainerInspectAndCopyTexts(t *testing.T) {
	started := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339Nano)
	output := `[{"Id":"abcdef123456","Created":"2026-12-20T10:00:00Z","RestartCount":3,"State":{"Status":"running","Running":true,"Paused":false,"Restarting":false,"OOMKilled":false,"Dead":false,"Pid":1234,"ExitCode":0,"StartedAt":"` + started + `","FinishedAt":"0001-01-01T00:00:00Z","Health":{"Status":"healthy"}},"Config":{"Image":"nginx:latest"},"HostConfig":{"RestartPolicy":{"Name":"unless-stopped"}},"Mounts":[{},{}],"NetworkSettings":{"Networks":{"shop_default":{}}}}]`
	details := parseContainerInspectOutput(output)
	if details.ID != "abcdef123456" || !details.Running || details.PID != 1234 || details.RestartCount != 3 || details.RestartPolicy != "unless-stopped" || details.Health != "healthy" || details.Image != "nginx:latest" || details.Mounts != 2 {
		t.Fatalf("unexpected inspect details: %+v", details)
	}
	if len(details.Networks) != 1 || details.Networks[0] != "shop_default" {
		t.Fatalf("unexpected networks: %+v", details.Networks)
	}
	container := Container{ID: "abcdef123456", Name: "web", Image: "nginx:latest", State: "running", Status: "Up 2 hours (healthy)", Health: "healthy", RunningFor: "2 hours", ComposeProject: "shop", ComposeService: "web", HasStats: true, CPU: 12.5, MemBytes: 50 * 1024 * 1024, MemLimit: 1024 * 1024 * 1024, MemPercent: 4.9, NetRxPerSec: 1200, NetTxPerSec: 3400}
	uptime := containerUptimeText(container, details)
	if uptime == "—" || uptime == "" {
		t.Fatalf("uptime must be computed from inspect StartedAt: %q", uptime)
	}
	text := containerDetailsText(container, details)
	for _, needle := range []string{"Контейнер: web", "Аптайм:", "Последний перезапуск:", "Перезапусков: 3", "политика: unless-stopped", "Сети: shop_default", "Монтирований: 2", "CPU: 12%"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("details text missing %q:\n%s", needle, text)
		}
	}
	report := containersTextReport(ContainerRuntime{Kind: "docker", Version: "24.0.7"}, []Container{container}, container.ID, details)
	for _, needle := range []string{"Контейнеры · Docker", "Имя\tСостояние", "web\trunning", "Перезапусков: 3"} {
		if !strings.Contains(report, needle) {
			t.Fatalf("containers report missing %q:\n%s", needle, report)
		}
	}
	compose := composeProjectsText([]ComposeProject{{Name: "shop", Status: "running(1)", ConfigFiles: "/srv/shop/compose.yml", Total: 1, Running: 1, Services: []ComposeService{{Name: "web", Total: 1, Running: 1}}}})
	for _, needle := range []string{"Проект\tСтатус", "shop\trunning(1)", "web (1/1)"} {
		if !strings.Contains(compose, needle) {
			t.Fatalf("compose text missing %q:\n%s", needle, compose)
		}
	}
	swarm := swarmText([]SwarmService{{Name: "api", Mode: "replicated", Replicas: "2/2", Image: "api", Ports: "80"}}, []SwarmNode{{Hostname: "node-1", Status: "Ready", Availability: "Active", ManagerStatus: "Leader", EngineVersion: "24.0.7"}}, []SwarmStack{{Name: "prod", Services: "2", Orchestrator: "swarm"}})
	for _, needle := range []string{"Сервис\tРежим\tРеплики", "api\treplicated\t2/2", "Узел\tСтатус", "Узлы Swarm", "node-1\tReady", "Стек\tСервисы", "prod\t2\tswarm"} {
		if !strings.Contains(swarm, needle) {
			t.Fatalf("swarm text missing %q:\n%s", needle, swarm)
		}
	}
}

func TestSelectingContainerAndServiceDoesNotAutoLoadLogs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.containerRuntime = ContainerRuntime{Kind: "docker", Command: "docker"}
	m.containerLogLines.SetLines([]string{"old container log"})
	m.selectContainer("abcdef123456", "web")
	m.mu.RLock()
	containerRunning := m.containerLogRunning
	containerLines := len(m.containerLogLines.Visible())
	containerStatus := m.containerLogStatus
	selectedContainer := m.selectedContainerID
	m.mu.RUnlock()
	if containerRunning || containerLines != 0 || containerStatus != "" || selectedContainer != "abcdef123456" {
		t.Fatalf("selecting a container must only clear logs, not load them: running=%v lines=%d status=%q", containerRunning, containerLines, containerStatus)
	}
	m.serviceLogLines.SetLines([]string{"old service log"})
	m.selectService("nginx.service", 0)
	m.mu.RLock()
	serviceRunning := m.serviceLogRunning
	serviceLines := len(m.serviceLogLines.Visible())
	serviceStatus := m.serviceLogStatus
	selectedService := m.selectedService
	m.mu.RUnlock()
	if serviceRunning || serviceLines != 0 || serviceStatus != "" || selectedService != "nginx.service" {
		t.Fatalf("selecting a service must only clear logs, not load them: running=%v lines=%d status=%q", serviceRunning, serviceLines, serviceStatus)
	}
}

func TestCopyContainerTextQueuesClipboardCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.activeTab = tabContainers
	m.containersStarted = true
	m.containersLoaded = true
	m.containerRuntime = ContainerRuntime{Kind: "docker", Version: "24.0.7"}
	m.containers = []Container{{ID: "abc123", Name: "web", Image: "nginx", State: "running", HasStats: true, CPU: 5}}
	m.selectedContainerID = "abc123"
	m.selectedContainerName = "web"
	var ops op.Ops
	router := new(input.Router)
	gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 860)), Source: router.Source()}
	previousClipboard := nativeClipboardWrite
	nativeClipboardWrite = func(string) error { return errors.New("stubbed") }
	defer func() { nativeClipboardWrite = previousClipboard }()
	m.containerDetailCopyClick.Click()
	m.layout(gtx)
	router.Frame(&ops)
	_, payload, ok := router.WriteClipboard()
	if !ok || !strings.Contains(string(payload), "Контейнер: web") {
		t.Fatalf("copy button did not queue clipboard payload: ok=%v payload=%q", ok, string(payload))
	}
}

func TestContainerCopyShortcutUsesSelection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "test", Host: "example.com", AppDir: t.TempDir()})
	m.activeTab = tabContainers
	m.containersStarted = true
	m.containersLoaded = true
	m.containerRuntime = ContainerRuntime{Kind: "docker", Command: "docker"}
	m.containers = []Container{{ID: "abc", Name: "web", Image: "nginx", State: "running"}}
	m.selectedContainerID = "abc"
	m.selectedContainerName = "web"
	m.containerLogLines.SetLines([]string{"log line one", "log line two"})

	var copied string
	previousClipboard := nativeClipboardWrite
	nativeClipboardWrite = func(text string) error {
		copied = text
		return nil
	}
	defer func() { nativeClipboardWrite = previousClipboard }()

	router := new(input.Router)
	render := func() {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 860))}
		m.layout(gtx)
		router.Frame(ops)
	}
	render()
	m.containerLogEditor.SetCaret(0, 3)
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 860))}
	gtx.Execute(key.FocusCmd{Tag: &m.containerLogEditor})
	m.layout(gtx)
	router.Frame(ops)
	router.Queue(key.Event{Name: "C", Modifiers: key.ModShortcut, State: key.Press})
	render()
	if copied != "log" {
		t.Fatalf("Cmd+C must copy the selected log text, got %q", copied)
	}
}

func TestLimitedBufferHandlesConcurrentWrites(t *testing.T) {
	buffer := &limitedBuffer{max: 1024 * 1024}
	chunk := strings.Repeat("line\n", 200)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = buffer.Write([]byte(chunk))
			}
		}()
	}
	wg.Wait()
	got := buffer.String()
	if strings.Count(got, "\n") != 2*20*200 {
		t.Fatalf("concurrent writes lost lines: got %d newlines", strings.Count(got, "\n"))
	}
}
