package ssh

import (
	"errors"
	"fmt"
	"time"

	"elka-desktop/backend/internal/apperror"
	xssh "golang.org/x/crypto/ssh"
)

// monitorConnectTimeout is deliberately longer than the terminal's 15 seconds: a monitoring
// connection often goes through a jump chain and is opened when the user is already busy, so a
// slow bastion should not turn into a failed window.
const monitorConnectTimeout = 30 * time.Second

// DialMonitorClient opens a dedicated connection for the native monitoring window. The window runs
// in its own process with its own connection, so closing it never disturbs the terminal session and
// a server with a tight MaxSessions limit is not asked to multiplex a collector over the shell.
func DialMonitorClient(config *SSHConnectionConfig) (*xssh.Client, []*xssh.Client, error) {
	if config == nil {
		return nil, nil, fmt.Errorf("monitoring connection settings are missing")
	}
	client, jumps, err := connectSSHWithTimeout(config, monitorConnectTimeout)
	if err != nil {
		if isAuthenticationFailure(err) {
			message := fmt.Sprintf("failed to connect to %s as %q", config.Host, config.Username)
			return nil, nil, apperror.SSHAuthenticationFailed(message, err)
		}
		return nil, nil, err
	}
	return client, jumps, nil
}

// SessionConfig returns a copy of the resolved connection settings for a live SSH session. The
// monitoring helper is a separate process and needs its own copy to dial the host without sharing
// the parent's network connection or memory.
func (s *SshService) SessionConfig(sessionID string) (SSHConnectionConfig, error) {
	s.mu.RLock()
	active, exists := s.sessions[sessionID]
	s.mu.RUnlock()
	if !exists || active == nil {
		return SSHConnectionConfig{}, apperror.SSHSessionNotFound()
	}
	if active.config == nil {
		return SSHConnectionConfig{}, errors.New("session has no connection settings")
	}
	return *active.config, nil
}
