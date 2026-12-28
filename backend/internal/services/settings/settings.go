package settings

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ColorPalette is a named snapshot of the whole appearance: application chrome, terminal colours,
// both fonts and the optional overrides. Storing only the six headline colours meant a saved theme
// silently dropped the font, the cursor shape and the sidebar tint, so switching back never restored
// the look the theme was saved from.
type ColorPalette struct {
	Name                    string `json:"name"`
	AppBackgroundColor      string `json:"appBackgroundColor"`
	AppForegroundColor      string `json:"appForegroundColor"`
	AppAccentColor          string `json:"appAccentColor"`
	AppFontFamily           string `json:"appFontFamily,omitempty"`
	TerminalBackgroundColor string `json:"terminalBackgroundColor"`
	TerminalForegroundColor string `json:"terminalForegroundColor"`
	TerminalCursorColor     string `json:"terminalCursorColor"`
	TerminalCursorStyle     string `json:"terminalCursorStyle,omitempty"`
	TerminalFontFamily      string `json:"terminalFontFamily,omitempty"`
	TerminalFontSize        int    `json:"terminalFontSize,omitempty"`
	SplitPaneBorderColor    string `json:"splitPaneBorderColor,omitempty"`
	SplitPaneHeaderColor    string `json:"splitPaneHeaderColor,omitempty"`
	ServerMetricsColor      string `json:"serverMetricsColor,omitempty"`
	SidebarColor            string `json:"sidebarColor,omitempty"`
	InputColor              string `json:"inputColor,omitempty"`
	RingColor               string `json:"ringColor,omitempty"`
}

type AppSettings struct {
	Language                 string `json:"language"`
	ShowHostGroups           bool   `json:"showHostGroups"`
	ShowSidebarToggle        bool   `json:"showSidebarToggle"`
	ServerMetrics            bool   `json:"serverMetrics"`
	InputBroadcastProtection bool   `json:"inputBroadcastProtection"`
	MonitorDebugLog          bool   `json:"monitorDebugLog"`
	ShowUpdateNotifications  bool   `json:"showUpdateNotifications"`
	// MonitorLogPath is read-only and filled by GetSettings so the settings page can show where
	// the monitoring helper writes its diagnostic log.
	MonitorLogPath        string         `json:"monitorLogPath,omitempty"`
	HostViewMode          string         `json:"hostViewMode"`
	GroupViewMode         string         `json:"groupViewMode"`
	AppBackgroundColor    string         `json:"appBackgroundColor,omitempty"`
	AppForegroundColor    string         `json:"appForegroundColor,omitempty"`
	AppAccentColor        string         `json:"appAccentColor,omitempty"`
	AppFontFamily         string         `json:"appFontFamily,omitempty"`
	TerminalBackground    string         `json:"terminalBackground,omitempty"`
	TerminalForeground    string         `json:"terminalForeground,omitempty"`
	TerminalCursor        string         `json:"terminalCursor,omitempty"`
	TerminalCursorStyle   string         `json:"terminalCursorStyle,omitempty"`
	TerminalFontFamily    string         `json:"terminalFontFamily,omitempty"`
	TerminalFontSize      int            `json:"terminalFontSize,omitempty"`
	TerminalScrollback    int            `json:"terminalScrollback,omitempty"`
	SplitPaneBorder       string         `json:"splitPaneBorder,omitempty"`
	SplitPaneHeaderColor  string         `json:"splitPaneHeaderColor,omitempty"`
	ServerMetricsColor    string         `json:"serverMetricsColor,omitempty"`
	SidebarColor          string         `json:"sidebarColor,omitempty"`
	InputColor            string         `json:"inputColor,omitempty"`
	RingColor             string         `json:"ringColor,omitempty"`
	SavedPalettes         []ColorPalette `json:"savedPalettes,omitempty"`
	GroupViewModeVersion  int            `json:"groupViewModeVersion,omitempty"`
	VaultDirectory        string         `json:"vaultDirectory"`
	PendingVaultDirectory string         `json:"pendingVaultDirectory,omitempty"`
	PendingVaultAction    string         `json:"pendingVaultAction,omitempty"`
}

// Terminal history limits. Every scrollback line costs the terminal three words per column of live
// memory in the webview, so the ceiling has to be a real number rather than "whatever was typed".
const (
	// DefaultTerminalScrollback is what a session gets when the settings file says nothing. A thousand
	// lines is xterm's own floor and covers a normal shell session without holding a build log.
	DefaultTerminalScrollback = 1000
	// MaxTerminalScrollback caps what may be asked for, so a mistyped value cannot turn into a
	// multi hundred megabyte buffer.
	MaxTerminalScrollback = 200000
)

// NormalizeTerminalScrollback keeps a stored or typed value inside the supported range. A zero means
// "not set" in a settings file written before the field existed, so it falls back to the default
// rather than silently disabling the history.
func NormalizeTerminalScrollback(value int) int {
	if value <= 0 {
		return DefaultTerminalScrollback
	}
	if value > MaxTerminalScrollback {
		return MaxTerminalScrollback
	}
	return value
}

type SettingsService struct {
	appDir       string
	configPath   string
	databaseName string
	app          *application.App
	restartApp   func()
	mutex        sync.RWMutex
}

func NewSettingsService(appDir, databaseName string, app *application.App, restartApp func()) *SettingsService {
	return &SettingsService{
		appDir:       appDir,
		configPath:   filepath.Join(appDir, "settings.json"),
		databaseName: databaseName,
		app:          app,
		restartApp:   restartApp,
	}
}

// monitorLogPath mirrors the path monitoring.Service uses for the helper diagnostic log.
func (s *SettingsService) monitorLogPath() string {
	return filepath.Join(s.appDir, "monitor-helper.log")
}

func (s *SettingsService) GetSettings() (AppSettings, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	settings := AppSettings{
		Language:                 "en",
		ShowHostGroups:           true,
		ShowSidebarToggle:        true,
		ServerMetrics:            true,
		InputBroadcastProtection: true,
		ShowUpdateNotifications:  true,
		HostViewMode:             "cards",
		GroupViewMode:            "tree",
		AppBackgroundColor:       "#09090b",
		AppForegroundColor:       "#fafafa",
		AppAccentColor:           "#e4e4e7",
		AppFontFamily:            "Geist Variable",
		TerminalBackground:       "#09090b",
		TerminalForeground:       "#fafafa",
		TerminalCursor:           "#fafafa",
		TerminalCursorStyle:      "block",
		TerminalFontFamily:       "Cascadia Code",
		TerminalFontSize:         14,
		TerminalScrollback:       DefaultTerminalScrollback,
		GroupViewModeVersion:     1,
		VaultDirectory:           s.appDir,
		MonitorLogPath:           s.monitorLogPath(),
	}

	data, err := os.ReadFile(s.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return settings, nil
		}
		return settings, err
	}

	settings.GroupViewModeVersion = 0
	err = json.Unmarshal(data, &settings)
	if err != nil {
		return settings, err
	}
	settings.MonitorLogPath = s.monitorLogPath()
	// A file written before the field existed leaves it at zero, which would otherwise read as "no
	// history at all" instead of "the default amount of history".
	if settings.TerminalScrollback != DefaultTerminalScrollback {
		settings.TerminalScrollback = NormalizeTerminalScrollback(settings.TerminalScrollback)
	}
	if settings.GroupViewModeVersion < 1 {
		settings.GroupViewMode = "tree"
		settings.GroupViewModeVersion = 1
		if err = s.writeSettings(settings); err != nil {
			return settings, err
		}
	}

	return settings, nil
}

func (s *SettingsService) SelectVaultDirectory() (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("directory picker is unavailable")
	}
	return s.app.Dialog.OpenFile().
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		SetTitle("Choose vault storage folder").
		PromptForSingleSelection()
}

// MoveVaultToDirectory schedules an offline database move and restarts the app.
func (s *SettingsService) MoveVaultToDirectory(directory string) error {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return fmt.Errorf("vault directory is required")
	}
	absolutePath, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(absolutePath, 0700); err != nil {
		return err
	}
	settings, err := s.GetSettings()
	if err != nil {
		return err
	}
	currentDirectory := settings.VaultDirectory
	if currentDirectory == "" {
		currentDirectory = s.appDir
	}
	currentAbsolute, err := filepath.Abs(currentDirectory)
	if err != nil {
		return err
	}
	if filepath.Clean(currentAbsolute) == filepath.Clean(absolutePath) {
		return nil
	}
	if s.databaseName == "" {
		return fmt.Errorf("database filename is not configured")
	}
	if err = destinationDatabaseIsEmpty(absolutePath, s.databaseName); err != nil {
		return err
	}
	if s.restartApp == nil {
		return fmt.Errorf("app restart is unavailable")
	}

	settings.PendingVaultDirectory = absolutePath
	settings.PendingVaultAction = "move"
	if err = s.SaveSettings(settings); err != nil {
		return err
	}
	s.restartApp()
	return nil
}

// SwitchVaultDirectory activates another vault directory without moving the current database.
func (s *SettingsService) SwitchVaultDirectory(directory string) error {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return fmt.Errorf("vault directory is required")
	}
	absolutePath, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(absolutePath, 0700); err != nil {
		return err
	}
	settings, err := s.GetSettings()
	if err != nil {
		return err
	}
	currentDirectory := settings.VaultDirectory
	if currentDirectory == "" {
		currentDirectory = s.appDir
	}
	currentAbsolute, err := filepath.Abs(currentDirectory)
	if err != nil {
		return err
	}
	if filepath.Clean(currentAbsolute) == filepath.Clean(absolutePath) {
		return nil
	}
	if s.restartApp == nil {
		return fmt.Errorf("app restart is unavailable")
	}

	settings.PendingVaultDirectory = absolutePath
	settings.PendingVaultAction = "switch"
	if err = s.SaveSettings(settings); err != nil {
		return err
	}
	s.restartApp()
	return nil
}

// ApplyPendingVaultDirectory runs before opening SQLite on startup or restart.
func ApplyPendingVaultDirectory(appDir, databaseName string) error {
	service := &SettingsService{
		appDir:       appDir,
		configPath:   filepath.Join(appDir, "settings.json"),
		databaseName: databaseName,
	}
	settings, err := service.GetSettings()
	if err != nil {
		return err
	}
	if settings.PendingVaultDirectory == "" {
		return nil
	}
	if settings.PendingVaultAction == "switch" {
		targetDirectory, err := filepath.Abs(settings.PendingVaultDirectory)
		if err != nil {
			return service.cancelPendingMove(settings, err)
		}
		if err = os.MkdirAll(targetDirectory, 0700); err != nil {
			return service.cancelPendingMove(settings, err)
		}
		settings.VaultDirectory = targetDirectory
		settings.PendingVaultDirectory = ""
		settings.PendingVaultAction = ""
		return service.SaveSettings(settings)
	}

	targetDirectory, err := filepath.Abs(settings.PendingVaultDirectory)
	if err != nil {
		return service.cancelPendingMove(settings, err)
	}
	currentDirectory := settings.VaultDirectory
	if currentDirectory == "" {
		currentDirectory = appDir
	}
	currentDirectory, err = filepath.Abs(currentDirectory)
	if err != nil {
		return service.cancelPendingMove(settings, err)
	}
	if filepath.Clean(currentDirectory) == filepath.Clean(targetDirectory) {
		settings.VaultDirectory = targetDirectory
		settings.PendingVaultDirectory = ""
		settings.PendingVaultAction = ""
		return service.SaveSettings(settings)
	}

	if err = os.MkdirAll(targetDirectory, 0700); err != nil {
		return service.cancelPendingMove(settings, err)
	}
	source := filepath.Join(currentDirectory, databaseName)
	destination := filepath.Join(targetDirectory, databaseName)
	if err = destinationDatabaseIsEmpty(targetDirectory, databaseName); err != nil {
		return service.cancelPendingMove(settings, err)
	}
	if err = copyDatabase(source, destination); err != nil {
		return service.cancelPendingMove(settings, err)
	}

	settings.VaultDirectory = targetDirectory
	settings.PendingVaultDirectory = ""
	settings.PendingVaultAction = ""
	if err = service.SaveSettings(settings); err != nil {
		_ = os.Remove(destination)
		_ = os.Remove(destination + "-wal")
		return err
	}
	_ = os.Remove(filepath.Join(currentDirectory, databaseName))
	_ = os.Remove(filepath.Join(currentDirectory, databaseName+"-wal"))
	_ = os.Remove(filepath.Join(currentDirectory, databaseName+"-shm"))
	return nil
}

func (s *SettingsService) cancelPendingMove(settings AppSettings, cause error) error {
	settings.PendingVaultDirectory = ""
	settings.PendingVaultAction = ""
	if err := s.SaveSettings(settings); err != nil {
		return fmt.Errorf("%v; clearing pending vault move failed: %w", cause, err)
	}
	return cause
}

func destinationDatabaseIsEmpty(directory, databaseName string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := filepath.Join(directory, databaseName+suffix)
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("a vault database already exists in the selected folder")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func copyDatabase(source, destination string) error {
	if _, err := os.Stat(source); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := copyFile(source, destination); err != nil {
		return err
	}
	if _, err := os.Stat(source + "-wal"); err == nil {
		if err = copyFile(source+"-wal", destination+"-wal"); err != nil {
			_ = os.Remove(destination)
			_ = os.Remove(destination + "-wal")
			return err
		}
	} else if !os.IsNotExist(err) {
		_ = os.Remove(destination)
		return err
	}
	return nil
}

func copyFile(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()

	info, err := input.Stat()
	if err != nil {
		return err
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(output, input)
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		_ = os.Remove(destination)
		return copyErr
	}
	if syncErr != nil {
		_ = os.Remove(destination)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(destination)
		return closeErr
	}
	return nil
}

func (s *SettingsService) SaveSettings(settings AppSettings) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	return s.writeSettings(settings)
}

func (s *SettingsService) writeSettings(settings AppSettings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(s.configPath, data, 0644)
}
