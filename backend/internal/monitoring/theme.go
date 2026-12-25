package monitoring

import (
	"encoding/json"
	"image/color"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gioui.org/widget/material"
)

const (
	themeDark  = "dark"
	themeLight = "light"
)

type themePalette struct {
	Name       string
	Bg         color.NRGBA
	Card       color.NRGBA
	Input      color.NRGBA
	Border     color.NRGBA
	Fg         color.NRGBA
	Muted      color.NRGBA
	Accent     color.NRGBA
	Good       color.NRGBA
	Warn       color.NRGBA
	Crit       color.NRGBA
	Grid       color.NRGBA
	GridSubtle color.NRGBA
	RowAlt     color.NRGBA
	Selection  color.NRGBA
	Track      color.NRGBA
}

var darkPalette = themePalette{
	Name:       themeDark,
	Bg:         color.NRGBA{R: 9, G: 9, B: 11, A: 255},
	Card:       color.NRGBA{R: 24, G: 24, B: 27, A: 255},
	Input:      color.NRGBA{R: 39, G: 39, B: 42, A: 255},
	Border:     color.NRGBA{R: 63, G: 63, B: 70, A: 255},
	Fg:         color.NRGBA{R: 250, G: 250, B: 250, A: 255},
	Muted:      color.NRGBA{R: 161, G: 161, B: 170, A: 255},
	Accent:     color.NRGBA{R: 56, G: 189, B: 248, A: 255},
	Good:       color.NRGBA{R: 52, G: 211, B: 153, A: 255},
	Warn:       color.NRGBA{R: 245, G: 158, B: 11, A: 255},
	Crit:       color.NRGBA{R: 239, G: 68, B: 68, A: 255},
	Grid:       color.NRGBA{R: 32, G: 32, B: 36, A: 255},
	GridSubtle: color.NRGBA{R: 25, G: 25, B: 28, A: 255},
	RowAlt:     color.NRGBA{R: 29, G: 29, B: 33, A: 255},
	Selection:  color.NRGBA{R: 56, G: 189, B: 248, A: 90},
	Track:      color.NRGBA{R: 39, G: 39, B: 42, A: 255},
}

var lightPalette = themePalette{
	Name:       themeLight,
	Bg:         color.NRGBA{R: 233, G: 238, B: 244, A: 255},
	Card:       color.NRGBA{R: 245, G: 247, B: 250, A: 255},
	Input:      color.NRGBA{R: 219, G: 226, B: 234, A: 255},
	Border:     color.NRGBA{R: 182, G: 194, B: 209, A: 255},
	Fg:         color.NRGBA{R: 11, G: 18, B: 32, A: 255},
	Muted:      color.NRGBA{R: 71, G: 85, B: 105, A: 255},
	Accent:     color.NRGBA{R: 30, G: 41, B: 59, A: 255},
	Good:       color.NRGBA{R: 4, G: 120, B: 87, A: 255},
	Warn:       color.NRGBA{R: 154, G: 52, B: 18, A: 255},
	Crit:       color.NRGBA{R: 185, G: 28, B: 28, A: 255},
	Grid:       color.NRGBA{R: 213, G: 221, B: 231, A: 255},
	GridSubtle: color.NRGBA{R: 225, G: 231, B: 239, A: 255},
	RowAlt:     color.NRGBA{R: 238, G: 242, B: 246, A: 255},
	Selection:  color.NRGBA{R: 37, G: 99, B: 235, A: 72},
	Track:      color.NRGBA{R: 213, G: 221, B: 231, A: 255},
}

var (
	colorBg         = darkPalette.Bg
	colorCard       = darkPalette.Card
	colorInput      = darkPalette.Input
	colorBorder     = darkPalette.Border
	colorFg         = darkPalette.Fg
	colorMuted      = darkPalette.Muted
	colorAccent     = darkPalette.Accent
	colorGood       = darkPalette.Good
	colorWarn       = darkPalette.Warn
	colorCrit       = darkPalette.Crit
	colorGrid       = darkPalette.Grid
	colorGridSubtle = darkPalette.GridSubtle
	colorRowAlt     = darkPalette.RowAlt
	colorSelection  = darkPalette.Selection
	colorTrack      = darkPalette.Track
	activeTheme     = themeDark
)

// lightChartColors maps the bright chart series colours to darker variants that stay readable on the
// light background. The dark theme keeps the original palette.
var lightChartColors = map[string]string{
	"#38bdf8": "#0284c7",
	"#34d399": "#059669",
	"#a78bfa": "#7c3aed",
	"#fb923c": "#ea580c",
	"#60a5fa": "#2563eb",
	"#fbbf24": "#d97706",
	"#f472b6": "#db2777",
	"#f87171": "#dc2626",
	"#fb7185": "#e11d48",
	"#818cf8": "#4f46e5",
	"#2dd4bf": "#0d9488",
	"#f97316": "#ea580c",
	"#e879f9": "#c026d3",
}

func applyPalette(p themePalette) {
	activeTheme = p.Name
	colorBg = p.Bg
	colorCard = p.Card
	colorInput = p.Input
	colorBorder = p.Border
	colorFg = p.Fg
	colorMuted = p.Muted
	colorAccent = p.Accent
	colorGood = p.Good
	colorWarn = p.Warn
	colorCrit = p.Crit
	colorGrid = p.Grid
	colorGridSubtle = p.GridSubtle
	colorRowAlt = p.RowAlt
	colorSelection = p.Selection
	colorTrack = p.Track
}

func (m *monitorApp) applyTheme(name string) {
	p := darkPalette
	if name == themeLight {
		p = lightPalette
	}
	m.themeName = p.Name
	m.theme.Palette = material.Palette{
		Bg:         p.Bg,
		Fg:         p.Fg,
		ContrastBg: p.Accent,
		ContrastFg: p.Bg,
	}
	applyPalette(p)
}

func (m *monitorApp) toggleTheme() {
	if m.themeName == themeLight {
		m.applyTheme(themeDark)
	} else {
		m.applyTheme(themeLight)
	}
	if err := saveMonitorTheme(m.cfg.AppDir, m.themeName); err != nil {
		log.Printf("monitor theme: save: %v", err)
	}
	m.invalidate()
}

func monitorThemePath(appDir string) string {
	return filepath.Join(appDir, "monitor-theme.json")
}

type monitorThemeFile struct {
	Theme string `json:"theme"`
}

func loadSavedMonitorTheme(appDir string) string {
	if appDir == "" {
		return ""
	}
	data, err := os.ReadFile(monitorThemePath(appDir))
	if err != nil {
		return ""
	}
	var saved monitorThemeFile
	if err := json.Unmarshal(data, &saved); err != nil {
		return ""
	}
	if saved.Theme == themeLight || saved.Theme == themeDark {
		return saved.Theme
	}
	return ""
}

func saveMonitorTheme(appDir, theme string) error {
	if appDir == "" {
		return nil
	}
	data, err := json.MarshalIndent(monitorThemeFile{Theme: theme}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(monitorThemePath(appDir), data, 0600)
}

// initialMonitorTheme prefers the theme chosen in the monitoring window. Without one it follows the
// main application's appearance, so opening monitoring from a light Elka theme starts light.
func initialMonitorTheme(appDir string) string {
	if saved := loadSavedMonitorTheme(appDir); saved != "" {
		return saved
	}
	if appDir == "" {
		return themeDark
	}
	data, err := os.ReadFile(filepath.Join(appDir, "settings.json"))
	if err != nil {
		return themeDark
	}
	var settings struct {
		AppBackgroundColor string `json:"appBackgroundColor"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return themeDark
	}
	if relativeLuminance(settings.AppBackgroundColor) > 0.4 {
		return themeLight
	}
	return themeDark
}

func relativeLuminance(hexValue string) float64 {
	hexValue = strings.TrimPrefix(strings.TrimSpace(hexValue), "#")
	if len(hexValue) != 6 {
		return 0
	}
	value, err := strconv.ParseUint(hexValue, 16, 32)
	if err != nil {
		return 0
	}
	channels := [3]float64{
		float64((value >> 16) & 0xff),
		float64((value >> 8) & 0xff),
		float64(value & 0xff),
	}
	for i, channel := range channels {
		v := channel / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		channels[i] = v
	}
	return channels[0]*0.2126 + channels[1]*0.7152 + channels[2]*0.0722
}
