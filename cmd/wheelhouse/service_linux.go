// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/helper"
)

// runService is `wheelhouse serve`, the snap's socket-activated service.
func runService(socket string) error {
	if os.Geteuid() != 0 {
		return errors.New("the snap's service runs as root")
	}
	l, err := helper.Listener(socket)
	if err != nil {
		return err
	}
	s := &helper.Service{Ops: helper.DefaultOps(), Authorize: helper.PolkitAuthorize, Idle: time.Minute}
	return s.Serve(l)
}
