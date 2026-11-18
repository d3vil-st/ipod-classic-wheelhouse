// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"net"
	"testing"
)

func TestInstanceLock(t *testing.T) {
	// Another process holding it: the name is taken.
	other, err := net.Listen("unix", "@"+instanceName)
	if err != nil {
		t.Skipf("a real wheelhouse is running here: %v", err)
	}
	if err := HoldInstanceLock(); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("HoldInstanceLock with the lock taken = %v", err)
	}
	other.Close()
	if err := HoldInstanceLock(); err != nil {
		t.Fatalf("HoldInstanceLock once free = %v", err)
	}
	if err := HoldInstanceLock(); err != nil {
		t.Fatalf("taking it again in the same process = %v", err)
	}
	instanceLock.Close()
	instanceLock = nil
}
