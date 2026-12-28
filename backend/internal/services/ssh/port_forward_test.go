package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// remoteForwardServer is a minimal sshd that supports tcpip-forward: it listens on the address
// requested by the client and opens a forwarded-tcpip channel for each accepted connection.
type remoteForwardServer struct {
	listener net.Listener
	config   *gossh.ServerConfig

	mu        sync.Mutex
	listeners map[string]net.Listener
}

func newRemoteForwardServer(t *testing.T) *remoteForwardServer {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	server := &remoteForwardServer{
		config: &gossh.ServerConfig{
			PasswordCallback: func(gossh.ConnMetadata, []byte) (*gossh.Permissions, error) {
				return nil, nil
			},
		},
		listeners: make(map[string]net.Listener),
	}
	server.config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server.listener = listener
	t.Cleanup(func() {
		_ = listener.Close()
		server.mu.Lock()
		for _, l := range server.listeners {
			_ = l.Close()
		}
		server.mu.Unlock()
	})
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go server.handle(conn)
		}
	}()
	return server
}

func (s *remoteForwardServer) handle(conn net.Conn) {
	serverConn, channels, requests, err := gossh.NewServerConn(conn, s.config)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer serverConn.Close()
	go func() {
		for channel := range channels {
			_ = channel.Reject(gossh.UnknownChannelType, "unsupported")
		}
	}()
	for request := range requests {
		switch request.Type {
		case "tcpip-forward":
			var payload struct {
				Addr string
				Port uint32
			}
			if err := gossh.Unmarshal(request.Payload, &payload); err != nil {
				_ = request.Reply(false, nil)
				continue
			}
			address := net.JoinHostPort(payload.Addr, strconv.Itoa(int(payload.Port)))
			listener, listenErr := net.Listen("tcp", address)
			if listenErr != nil {
				_ = request.Reply(false, nil)
				continue
			}
			s.mu.Lock()
			s.listeners[address] = listener
			s.mu.Unlock()
			_ = request.Reply(true, nil)
			go s.acceptForwarded(listener, serverConn, payload.Addr, payload.Port)
		case "cancel-tcpip-forward":
			var payload struct {
				Addr string
				Port uint32
			}
			if err := gossh.Unmarshal(request.Payload, &payload); err == nil {
				address := net.JoinHostPort(payload.Addr, strconv.Itoa(int(payload.Port)))
				s.mu.Lock()
				listener := s.listeners[address]
				delete(s.listeners, address)
				s.mu.Unlock()
				if listener != nil {
					_ = listener.Close()
				}
			}
			_ = request.Reply(true, nil)
		default:
			if request.WantReply {
				_ = request.Reply(false, nil)
			}
		}
	}
}

func (s *remoteForwardServer) acceptForwarded(listener net.Listener, serverConn *gossh.ServerConn, listenAddr string, listenPort uint32) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func(incoming net.Conn) {
			defer incoming.Close()
			remote := incoming.RemoteAddr().(*net.TCPAddr)
			payload := struct {
				Addr       string
				Port       uint32
				OriginAddr string
				OriginPort uint32
			}{
				Addr:       listenAddr,
				Port:       listenPort,
				OriginAddr: remote.IP.String(),
				OriginPort: uint32(remote.Port),
			}
			channel, requests, err := serverConn.OpenChannel("forwarded-tcpip", gossh.Marshal(&payload))
			if err != nil {
				return
			}
			go gossh.DiscardRequests(requests)
			done := make(chan struct{}, 2)
			go func() {
				_, _ = io.Copy(channel, incoming)
				done <- struct{}{}
			}()
			go func() {
				_, _ = io.Copy(incoming, channel)
				done <- struct{}{}
			}()
			<-done
			_ = channel.Close()
			_ = incoming.Close()
			<-done
		}(conn)
	}
}

func TestRemotePortForwardReachesLocalTarget(t *testing.T) {
	server := newRemoteForwardServer(t)

	// Local service that should receive traffic arriving on the remote listening port.
	localListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer localListener.Close()
	go func() {
		for {
			conn, acceptErr := localListener.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.WriteString(c, "from-local-service")
			}(conn)
		}
	}()

	// Reserve a free port, then release it so the remote server can bind it.
	probe, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	remotePort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	targetPort := localListener.Addr().(*net.TCPAddr).Port
	serverAddr := server.listener.Addr().(*net.TCPAddr)
	client, jumps, err := connectSSH(&SSHConnectionConfig{
		Host:     serverAddr.IP.String(),
		Port:     serverAddr.Port,
		Username: "tester",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("connect to test ssh server: %v", err)
	}
	defer func() {
		_ = client.Close()
		closeJumpClients(jumps)
	}()

	forwarder, err := startPortForward(client, SSHPortForward{
		Mode:          string(SSHPortForwardRemote),
		ListenAddress: "0.0.0.0",
		ListenPort:    remotePort,
		TargetAddress: "127.0.0.1",
		TargetPort:    targetPort,
	})
	if err != nil {
		t.Fatalf("start remote forwarding on 0.0.0.0:%d: %v", remotePort, err)
	}
	defer forwarder.Close()

	var conn net.Conn
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err = net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(remotePort)), 500*time.Millisecond)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("connect through remote forward: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	data, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read forwarded response: %v", err)
	}
	if string(data) != "from-local-service" {
		t.Fatalf("unexpected forwarded response: %q", data)
	}
}

func TestPortForwardFailureIncludesActionableRemoteHint(t *testing.T) {
	message := portForwardFailure(SSHPortForward{
		Mode:          string(SSHPortForwardRemote),
		ListenAddress: "0.0.0.0",
		ListenPort:    8080,
		TargetAddress: "192.168.0.114",
		TargetPort:    8080,
	}, errors.New("ssh: tcpip-forward request denied by peer"))
	for _, needle := range []string{"failed to start port forwarding", "0.0.0.0:8080", "192.168.0.114:8080", "tcpip-forward request denied", "GatewayPorts", "AllowTcpForwarding"} {
		if !strings.Contains(message, needle) {
			t.Fatalf("port forwarding failure must contain %q: %s", needle, message)
		}
	}
}
