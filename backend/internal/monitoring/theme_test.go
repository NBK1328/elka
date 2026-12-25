package monitoring

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestMonitoringThemeFollowsAppAppearance(t *testing.T) {
	defer applyPalette(darkPalette)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"appBackgroundColor":"#f8fafc"}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "theme", Host: "h", AppDir: dir})
	if m.themeName != themeLight {
		t.Fatalf("expected light theme from light app settings, got %q", m.themeName)
	}
	if colorBg != lightPalette.Bg || colorFg != lightPalette.Fg {
		t.Fatalf("light palette was not applied: bg=%v fg=%v", colorBg, colorFg)
	}
	if m.theme.Palette.Bg != lightPalette.Bg || m.theme.Palette.Fg != lightPalette.Fg {
		t.Fatalf("material theme palette was not updated: %+v", m.theme.Palette)
	}
}

func TestMonitoringThemeTogglePersists(t *testing.T) {
	defer applyPalette(darkPalette)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "theme", Host: "h", AppDir: dir})
	if m.themeName != themeDark {
		t.Fatalf("expected dark theme by default, got %q", m.themeName)
	}
	m.toggleTheme()
	if m.themeName != themeLight || colorBg != lightPalette.Bg {
		t.Fatalf("toggle did not switch to light theme: %q %v", m.themeName, colorBg)
	}
	if got := loadSavedMonitorTheme(dir); got != themeLight {
		t.Fatalf("expected saved light theme, got %q", got)
	}
	next := newMonitorApp(ctx, cancel, WindowConfig{Title: "theme", Host: "h", AppDir: dir})
	if next.themeName != themeLight {
		t.Fatalf("saved light theme was not restored, got %q", next.themeName)
	}
	next.toggleTheme()
	if next.themeName != themeDark || colorBg != darkPalette.Bg {
		t.Fatalf("toggle did not switch back to dark theme: %q %v", next.themeName, colorBg)
	}
}

func TestLightThemeLayoutAllTabs(t *testing.T) {
	defer applyPalette(darkPalette)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"appBackgroundColor":"#f8fafc"}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := newMonitorApp(ctx, cancel, WindowConfig{Title: "theme", Host: "h", AppDir: dir})
	m.current = Sample{CPU: 12, Memory: 40, Cores: 2}
	m.hasCurrent = true
	m.systemProcessesLoaded = true
	m.systemPortsLoaded = true
	m.systemTimersLoaded = true
	m.systemProcesses = []SystemProcess{{PID: 1, User: "root", CPU: 0.5, Memory: 0.1, RSSKB: 12000, State: "Ss", Elapsed: "10:00", Command: "/sbin/init"}}
	m.systemPorts = []SystemPort{{Protocol: "tcp", Address: "0.0.0.0", Port: 22, State: "LISTEN", Process: "sshd", PID: 1234}}
	m.systemTimers = []SystemTimer{{Kind: "cron", Source: "crontab (root)", Schedule: "0 3 * * *", Next: "—", Last: "—", Target: "/usr/bin/backup.sh"}}
	var ops op.Ops
	router := new(input.Router)
	for tab := 0; tab < len(tabTitles); tab++ {
		m.activeTab = tab
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(1280, 860))}
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("light theme tab %d panic: %v", tab, recovered)
				}
			}()
			m.layout(gtx)
		}()
		router.Frame(&ops)
		ops = op.Ops{}
	}
}
