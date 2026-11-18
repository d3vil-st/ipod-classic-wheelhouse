// SPDX-License-Identifier: GPL-3.0-or-later

package helper

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceAuthorizesEachSession(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "helper.sock")
	l, err := Listener(sock)
	if err != nil {
		t.Fatal(err)
	}
	allow := make(chan bool, 2)
	allow <- false
	allow <- true
	afters := 0
	s := &Service{Ops: fakeOps(t, &afters), Idle: 300 * time.Millisecond,
		Authorize: func(conn *net.UnixConn) error {
			if _, err := peerCred(conn); err != nil {
				t.Errorf("peerCred: %v", err)
			}
			if !<-allow {
				return errors.New("not authorized to manage the iPod")
			}
			return nil
		}}
	served := make(chan error, 1)
	go func() { served <- s.Serve(l) }()

	if _, err := Dial(sock); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("refused session: %v", err)
	}
	c, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := c.Info(); err != nil || info.SerialNumber != "SERIAL1" {
		t.Fatalf("Info = %+v, %v", info, err)
	}
	c.Close()

	// No session left: the service exits after Idle.
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not exit when idle")
	}
}

func TestProcessStartTime(t *testing.T) {
	if st, err := processStartTime(1); err != nil || st == 0 {
		t.Fatalf("processStartTime(1) = %d, %v", st, err)
	}
}
