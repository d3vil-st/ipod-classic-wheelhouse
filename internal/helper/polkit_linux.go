// SPDX-License-Identifier: GPL-3.0-or-later

package helper

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/godbus/dbus/v5"
)

// PolkitAction is the action the snap's service asks polkit about. Its
// policy (packaging/linux/io.github.d3vil_st.wheelhouse.policy) ships in
// the snap and is installed by snapd with the polkit interface, and
// removed with the snap.
const PolkitAction = "io.github.d3vil_st.wheelhouse.manage-ipod"

// PolkitAuthorize asks polkit whether the process connected on conn may
// manage the iPod, letting polkit ask that user for the administrator
// password through their desktop's agent.
func PolkitAuthorize(conn *net.UnixConn) error {
	cred, err := peerCred(conn)
	if err != nil {
		return fmt.Errorf("who is connecting: %w", err)
	}
	start, err := processStartTime(cred.Pid)
	if err != nil {
		return fmt.Errorf("who is connecting: %w", err)
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return fmt.Errorf("polkit: %w", err)
	}
	defer bus.Close()
	subject := struct {
		Kind    string
		Details map[string]dbus.Variant
	}{"unix-process", map[string]dbus.Variant{
		"pid":        dbus.MakeVariant(uint32(cred.Pid)),
		"start-time": dbus.MakeVariant(start),
		"uid":        dbus.MakeVariant(int32(cred.Uid)),
	}}
	var result struct {
		IsAuthorized bool
		IsChallenge  bool
		Details      map[string]string
	}
	const allowUserInteraction = uint32(1)
	err = bus.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").
		Call("org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0,
			subject, PolkitAction, map[string]string{}, allowUserInteraction, "").
		Store(&result)
	if err != nil {
		return fmt.Errorf("polkit: %w", err)
	}
	if !result.IsAuthorized {
		if result.Details["polkit.dismissed"] != "" {
			return errors.New("the administrator password was not given")
		}
		return errors.New("not authorized to manage the iPod")
	}
	return nil
}

func peerCred(conn *net.UnixConn) (*syscall.Ucred, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return cred, credErr
}

// processStartTime is field 22 of /proc/<pid>/stat (clock ticks since
// boot), which polkit checks so a reused pid can't borrow a decision.
func processStartTime(pid int32) (uint64, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(int(pid)) + "/stat")
	if err != nil {
		return 0, err
	}
	s := string(b)
	// The command name (field 2) is in parentheses and may hold spaces.
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, errors.New("unexpected /proc stat format")
	}
	fields := strings.Fields(s[i+1:])
	// fields[0] is field 3 (state); field 22 is fields[19].
	if len(fields) < 20 {
		return 0, errors.New("unexpected /proc stat format")
	}
	return strconv.ParseUint(fields[19], 10, 64)
}
