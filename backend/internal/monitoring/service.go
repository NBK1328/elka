package monitoring

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"elka-desktop/backend/internal/services/ssh"
)

// Service exposes the only bridge the Wails window needs: open a separate native monitoring
// process for a live SSH session. Everything else (plots, logs, tools, snapshots) lives in the
// helper process and never enters the webview.
type Service struct {
	ssh    *ssh.SshService
	appDir string

	mu      sync.Mutex
	running map[string]*runningMonitor
}

type runningMonitor struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

func NewService(sshService *ssh.SshService, appDir string) *Service {
	return &Service{
		ssh:     sshService,
		appDir:  appDir,
		running: make(map[string]*runningMonitor),
	}
}

// Open starts a standalone native Go monitoring window for the given connected terminal session.
// The connection settings are handed to the child over stdin so credentials never appear in the
// process list or environment.
func (s *Service) Open(sessionID, title string, debugLog bool) error {
	connection, err := s.ssh.SessionConfig(sessionID)
	if err != nil {
		return err
	}
	if title == "" {
		title = connection.Host
	}

	s.mu.Lock()
	if _, exists := s.running[sessionID]; exists {
		s.mu.Unlock()
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("locate the application executable: %w", err)
	}
	cmd := exec.Command(executable, "--monitor-helper")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("prepare monitoring input: %w", err)
	}
	var logFile *os.File
	if debugLog {
		logFile, err = os.OpenFile(filepath.Join(s.appDir, "monitor-helper.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			cmd.Stdout = logFile
			cmd.Stderr = logFile
		}
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		if logFile != nil {
			_ = logFile.Close()
		}
		s.mu.Unlock()
		return fmt.Errorf("start the monitoring window: %w", err)
	}
	monitor := &runningMonitor{cmd: cmd, stdin: stdin}
	s.running[sessionID] = monitor
	s.mu.Unlock()
	if logFile != nil {
		_, _ = fmt.Fprintf(logFile, "--- launch session=%s title=%q host=%s ---\n", sessionID, title, connection.Host)
	}

	config := WindowConfig{
		SessionID:  sessionID,
		Title:      title,
		Host:       connection.Host,
		AppDir:     s.appDir,
		DebugLog:   debugLog,
		Connection: connection,
	}
	if err := json.NewEncoder(stdin).Encode(config); err != nil {
		_ = cmd.Process.Kill()
		_ = stdin.Close()
		s.forget(sessionID, monitor)
		return fmt.Errorf("send monitoring configuration: %w", err)
	}
	// Keep the write end of stdin open for the lifetime of the helper. It doubles as a parent
	// lifetime pipe: when the main application exits, the pipe closes and the helper shuts down.

	go func() {
		waitErr := cmd.Wait()
		if logFile != nil {
			_, _ = fmt.Fprintf(logFile, "--- helper exited: %v ---\n", waitErr)
			_ = logFile.Close()
		}
		s.forget(sessionID, monitor)
	}()
	return nil
}

// CloseAll closes the parent-lifetime pipes of every running monitoring helper. The helpers see
// EOF on stdin, stop their SSH sessions/tools and exit, taking their native windows with them.
// This is called when the main application is closing so monitor windows are not left orphaned.
func (s *Service) CloseAll() {
	s.mu.Lock()
	monitors := make([]*runningMonitor, 0, len(s.running))
	for _, monitor := range s.running {
		monitors = append(monitors, monitor)
	}
	s.mu.Unlock()
	for _, monitor := range monitors {
		_ = monitor.stdin.Close()
	}
}

func (s *Service) forget(sessionID string, monitor *runningMonitor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, exists := s.running[sessionID]; exists && current == monitor {
		delete(s.running, sessionID)
	}
}
