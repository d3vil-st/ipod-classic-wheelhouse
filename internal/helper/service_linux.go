// SPDX-License-Identifier: GPL-3.0-or-later

package helper

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// SocketPath is where the snap's service listens ($SNAP_COMMON, which
// every app of the snap can reach; snapcraft.yaml's sockets: entry).
func SocketPath() string {
	if dir := os.Getenv("SNAP_COMMON"); dir != "" {
		return filepath.Join(dir, "helper.sock")
	}
	return ""
}

// ErrNoService means the snap's service can't be reached (its socket is
// missing: the snap's interfaces are not connected, or it is not a snap).
var ErrNoService = errors.New("wheelhouse's service is not reachable")

// Dial opens a session with the snap's service. It returns once polkit
// has decided (the user has answered the password prompt).
func Dial(path string) (*Client, error) {
	if path == "" {
		return nil, ErrNoService
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoService, err)
	}
	c, err := NewClient(conn, conn, conn.Close)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// Authorizer decides whether the process at the other end of conn may
// use the service (polkit in the snap; a stub in tests).
type Authorizer func(conn *net.UnixConn) error

// Service is `wheelhouse serve`: the snap's root service. systemd starts
// it when the GUI connects (socket activation), and it exits after idle
// with no session open; it is started again on the next connection.
type Service struct {
	Ops       Ops
	Authorize Authorizer
	Idle      time.Duration // 0: never exit

	mu       sync.Mutex // one request at a time, across sessions
	sessions sync.WaitGroup
	open     int
	openMu   sync.Mutex
}

// Listener is the socket systemd passed (LISTEN_FDS), or, outside socket
// activation, a new one at path (for development).
func Listener(path string) (*net.UnixListener, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) && os.Getenv("LISTEN_FDS") != "" {
		n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS"))
		if n < 1 {
			return nil, errors.New("LISTEN_FDS: no socket passed")
		}
		l, err := net.FileListener(os.NewFile(3, "systemd-socket"))
		if err != nil {
			return nil, err
		}
		ul, ok := l.(*net.UnixListener)
		if !ok {
			return nil, errors.New("the passed socket is not a unix socket")
		}
		return ul, nil
	}
	if path == "" {
		return nil, errors.New("no socket: not socket-activated and no --socket given")
	}
	_ = os.Remove(path)
	return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
}

// Serve accepts sessions on l until it has been idle (no session) for
// s.Idle.
func (s *Service) Serve(l *net.UnixListener) error {
	defer l.Close()
	for {
		if s.Idle > 0 {
			_ = l.SetDeadline(time.Now().Add(s.Idle))
		}
		conn, err := l.AcceptUnix()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if s.openSessions() == 0 {
					s.sessions.Wait()
					return nil
				}
				continue
			}
			return err
		}
		s.addSession(1)
		go func() {
			defer s.addSession(-1)
			defer conn.Close()
			if err := s.Authorize(conn); err != nil {
				_ = sendRefusal(conn, err)
				return
			}
			if sendReady(conn) != nil {
				return
			}
			if err := serve(conn, conn, s.Ops, &s.mu); err != nil {
				fmt.Fprintln(os.Stderr, "wheelhouse serve: session:", err)
			}
		}()
	}
}

func (s *Service) addSession(d int) {
	s.openMu.Lock()
	s.open += d
	s.openMu.Unlock()
	if d > 0 {
		s.sessions.Add(1)
	} else {
		s.sessions.Done()
	}
}

func (s *Service) openSessions() int {
	s.openMu.Lock()
	defer s.openMu.Unlock()
	return s.open
}
