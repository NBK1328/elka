package monitoring

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	"elka-desktop/backend/internal/services/ssh"
)

const (
	// SampleBufferLimit holds two hours at the one-second polling rate. The terminal keeps 1000
	// scrollback lines by default, so the monitor deliberately keeps a much deeper history.
	SampleBufferLimit = 7200
	// LogBufferLimit is the cap for service logs and tool output. It is ten times the default
	// terminal scrollback and is trimmed from the front when the next line arrives.
	LogBufferLimit = 10000
	// MaxRequestLines is the largest one-shot log/tail request the UI may send.
	MaxRequestLines = 10000
	// MaxSnapshotToolLines keeps snapshots from turning into multi-megabyte logs by default.
	MaxSnapshotToolLines = 200
)

// WindowConfig is the complete input of the native monitoring helper process. Credentials travel
// over stdin, never through the command line or environment where other processes could read them.
type WindowConfig struct {
	SessionID  string                  `json:"sessionId"`
	Title      string                  `json:"title"`
	Host       string                  `json:"host"`
	AppDir     string                  `json:"appDir"`
	DebugLog   bool                    `json:"debugLog"`
	Connection ssh.SSHConnectionConfig `json:"connection"`
}

// Thresholds are the critical levels drawn on the charts and reported in the header.
type Thresholds struct {
	CPUWarn         float64 `json:"cpuWarn"`
	CPUCrit         float64 `json:"cpuCrit"`
	IOWaitWarn      float64 `json:"ioWaitWarn"`
	IOWaitCrit      float64 `json:"ioWaitCrit"`
	RAMWarn         float64 `json:"ramWarn"`
	RAMCrit         float64 `json:"ramCrit"`
	SwapWarn        float64 `json:"swapWarn"`
	SwapCrit        float64 `json:"swapCrit"`
	DiskWarn        float64 `json:"diskWarn"`
	DiskCrit        float64 `json:"diskCrit"`
	DiskAwaitWarn   float64 `json:"diskAwaitWarn"`
	DiskAwaitCrit   float64 `json:"diskAwaitCrit"`
	LoadPerCoreWarn float64 `json:"loadPerCoreWarn"`
	LoadPerCoreCrit float64 `json:"loadPerCoreCrit"`
}

func DefaultThresholds() Thresholds {
	return Thresholds{
		CPUWarn:         80,
		CPUCrit:         95,
		IOWaitWarn:      10,
		IOWaitCrit:      25,
		RAMWarn:         85,
		RAMCrit:         95,
		SwapWarn:        50,
		SwapCrit:        80,
		DiskWarn:        80,
		DiskCrit:        90,
		DiskAwaitWarn:   20,
		DiskAwaitCrit:   100,
		LoadPerCoreWarn: 1,
		LoadPerCoreCrit: 2,
	}
}

func (t Thresholds) normalized() Thresholds {
	clampPair := func(warn, crit *float64) {
		if *warn <= 0 {
			*warn = 1
		}
		if *crit <= *warn {
			*crit = *warn + 1
		}
	}
	clampPair(&t.CPUWarn, &t.CPUCrit)
	clampPair(&t.IOWaitWarn, &t.IOWaitCrit)
	clampPair(&t.RAMWarn, &t.RAMCrit)
	clampPair(&t.SwapWarn, &t.SwapCrit)
	clampPair(&t.DiskWarn, &t.DiskCrit)
	clampPair(&t.DiskAwaitWarn, &t.DiskAwaitCrit)
	clampPair(&t.LoadPerCoreWarn, &t.LoadPerCoreCrit)
	return t
}

func ReadWindowConfig(r io.Reader) (WindowConfig, error) {
	var config WindowConfig
	if err := json.NewDecoder(r).Decode(&config); err != nil {
		return WindowConfig{}, err
	}
	if config.Host == "" {
		config.Host = config.Connection.Host
	}
	if config.Title == "" {
		config.Title = config.Host
	}
	return config, nil
}

func thresholdsPath(appDir string) string {
	return filepath.Join(appDir, "monitor-thresholds.json")
}

func loadThresholds(appDir string) Thresholds {
	thresholds := DefaultThresholds()
	if appDir == "" {
		return thresholds
	}
	data, err := os.ReadFile(thresholdsPath(appDir))
	if err != nil {
		return thresholds
	}
	if err := json.Unmarshal(data, &thresholds); err != nil {
		return DefaultThresholds()
	}
	return thresholds.normalized()
}

func saveThresholds(appDir string, thresholds Thresholds) error {
	if appDir == "" {
		return nil
	}
	data, err := json.MarshalIndent(thresholds.normalized(), "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(thresholdsPath(appDir), data, 0600)
}
