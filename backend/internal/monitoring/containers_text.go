package monitoring

import (
	"fmt"
	"strings"
	"time"
)

func parseContainerTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.IsZero() || parsed.Year() <= 1 {
		return time.Time{}, false
	}
	return parsed, true
}

func formatContainerTime(value time.Time) string {
	return value.Local().Format("02.01.2006 15:04:05")
}

func containerUptimeText(container Container, details ContainerDetails) string {
	if details.Running {
		if started, ok := parseContainerTime(details.StartedAt); ok {
			if seconds := time.Since(started).Seconds(); seconds >= 0 {
				return formatUptime(seconds)
			}
		}
	}
	if container.State == "running" {
		if started, ok := parseContainerTime(container.StartedAt); ok {
			if seconds := time.Since(started).Seconds(); seconds >= 0 {
				return formatUptime(seconds)
			}
		}
		if strings.TrimSpace(container.RunningFor) != "" {
			return container.RunningFor
		}
	}
	return "—"
}

func containerDetailsText(container Container, details ContainerDetails) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Контейнер: %s\n", container.Name)
	fmt.Fprintf(&b, "ID: %s\n", container.ID)
	fmt.Fprintf(&b, "Образ: %s\n", container.Image)
	state := container.State
	if container.Health != "" {
		state += " (" + container.Health + ")"
	}
	fmt.Fprintf(&b, "Состояние: %s · %s\n", state, container.Status)
	fmt.Fprintf(&b, "Аптайм: %s\n", containerUptimeText(container, details))
	if details.ID != "" {
		if started, ok := parseContainerTime(details.StartedAt); ok {
			if details.RestartCount > 0 {
				fmt.Fprintf(&b, "Последний перезапуск: %s\n", formatContainerTime(started))
			} else {
				fmt.Fprintf(&b, "Последний запуск: %s\n", formatContainerTime(started))
			}
		}
		if finished, ok := parseContainerTime(details.FinishedAt); ok {
			fmt.Fprintf(&b, "Последняя остановка: %s\n", formatContainerTime(finished))
		}
		if details.RestartCount > 0 || details.RestartPolicy != "" {
			fmt.Fprintf(&b, "Перезапусков: %s", formatCount(details.RestartCount))
			if details.RestartPolicy != "" {
				fmt.Fprintf(&b, " · политика: %s", details.RestartPolicy)
			}
			b.WriteByte('\n')
		}
		if created, ok := parseContainerTime(details.Created); ok {
			fmt.Fprintf(&b, "Создан: %s\n", formatContainerTime(created))
		}
		if details.Running && details.PID > 0 {
			fmt.Fprintf(&b, "PID: %s\n", formatCount(details.PID))
		}
		if !details.Running && (details.Status != "" || details.ExitCode != 0 || details.OOMKilled) {
			fmt.Fprintf(&b, "Код выхода: %s · OOMKilled: %t\n", formatCount(details.ExitCode), details.OOMKilled)
		}
		if len(details.Networks) > 0 {
			fmt.Fprintf(&b, "Сети: %s\n", strings.Join(details.Networks, ", "))
		}
		if details.Mounts > 0 {
			fmt.Fprintf(&b, "Монтирований: %d\n", details.Mounts)
		}
	}
	if container.ComposeProject != "" {
		fmt.Fprintf(&b, "Compose: %s / %s\n", container.ComposeProject, container.ComposeService)
	}
	if container.SwarmService != "" {
		fmt.Fprintf(&b, "Swarm: %s / %s\n", container.SwarmService, container.SwarmTask)
	}
	if container.Ports != "" {
		fmt.Fprintf(&b, "Порты: %s\n", container.Ports)
	}
	if container.HasStats {
		fmt.Fprintf(&b, "CPU: %s\n", formatPercent(container.CPU))
		fmt.Fprintf(&b, "Память: %s / %s (%s)\n", formatBytes(container.MemBytes), formatBytes(container.MemLimit), formatPercent(container.MemPercent))
		fmt.Fprintf(&b, "PIDs: %s\n", formatCount(container.PIDs))
		fmt.Fprintf(&b, "Сеть: ↓ %s · ↑ %s\n", formatRate(container.NetRxPerSec), formatRate(container.NetTxPerSec))
		fmt.Fprintf(&b, "Блок I/O: чт. %s · зап. %s\n", formatRate(container.BlockReadPerSec), formatRate(container.BlockWritePerSec))
	}
	return strings.TrimRight(b.String(), "\n")
}

func containersTextReport(runtime ContainerRuntime, containers []Container, selectedID string, details ContainerDetails) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Контейнеры · %s\n", runtime.summary())
	b.WriteString("Имя\tСостояние\tОбраз\tCPU\tПамять\tАптайм\tПерезапуски\tCompose/Swarm\n")
	var selected *Container
	for index := range containers {
		container := &containers[index]
		uptime := containerUptimeText(*container, ContainerDetails{})
		if container.ID == selectedID {
			uptime = containerUptimeText(*container, details)
			selected = container
		}
		restarts := ""
		if container.ID == selectedID && details.ID != "" {
			restarts = formatCount(details.RestartCount)
		}
		scope := ""
		if container.ComposeProject != "" {
			scope = "compose:" + container.ComposeProject
			if container.ComposeService != "" {
				scope += "/" + container.ComposeService
			}
		} else if container.SwarmService != "" {
			scope = "swarm:" + container.SwarmService
		}
		cpu, memory := "—", "—"
		if container.HasStats {
			cpu = formatPercent(container.CPU)
			memory = formatBytes(container.MemBytes)
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", container.Name, container.State, container.Image, cpu, memory, uptime, restarts, scope)
	}
	if selected != nil {
		b.WriteString("\n")
		b.WriteString(containerDetailsText(*selected, details))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

func composeProjectsText(projects []ComposeProject) string {
	var b strings.Builder
	b.WriteString("Проект\tСтатус\tСервисы\tКонтейнеры\tConfig files\n")
	for _, project := range projects {
		services := make([]string, 0, len(project.Services))
		for _, service := range project.Services {
			services = append(services, fmt.Sprintf("%s (%d/%d)", service.Name, service.Running, service.Total))
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%d/%d\t%s\n", project.Name, project.Status, strings.Join(services, ", "), project.Running, project.Total, project.ConfigFiles)
	}
	return strings.TrimRight(b.String(), "\n")
}

func swarmServicesText(services []SwarmService) string {
	var b strings.Builder
	b.WriteString("Сервис\tРежим\tРеплики\tОбраз\tПорты\n")
	for _, service := range services {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", service.Name, service.Mode, service.Replicas, service.Image, service.Ports)
	}
	return strings.TrimRight(b.String(), "\n")
}

func swarmNodesText(nodes []SwarmNode) string {
	var b strings.Builder
	b.WriteString("Узел\tСтатус\tДоступность\tManager\tEngine\n")
	for _, node := range nodes {
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", node.Hostname, node.Status, node.Availability, node.ManagerStatus, node.EngineVersion)
	}
	return strings.TrimRight(b.String(), "\n")
}

func swarmStacksText(stacks []SwarmStack) string {
	var b strings.Builder
	b.WriteString("Стек\tСервисы\tOrchestrator\n")
	for _, stack := range stacks {
		fmt.Fprintf(&b, "%s\t%s\t%s\n", stack.Name, stack.Services, stack.Orchestrator)
	}
	return strings.TrimRight(b.String(), "\n")
}

func swarmText(services []SwarmService, nodes []SwarmNode, stacks []SwarmStack) string {
	var b strings.Builder
	b.WriteString("Сервисы Swarm\n")
	b.WriteString(swarmServicesText(services))
	b.WriteString("\n\nУзлы Swarm\n")
	b.WriteString(swarmNodesText(nodes))
	b.WriteString("\n\nСтеки\n")
	b.WriteString(swarmStacksText(stacks))
	return b.String()
}
