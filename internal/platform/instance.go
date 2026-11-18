// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "errors"

// ErrAlreadyRunning means another wheelhouse holds the instance lock.
var ErrAlreadyRunning = errors.New("another wheelhouse is running; close it first " +
	"(only one may use the iPod at a time)")

// instanceName names the lock on every OS.
const instanceName = "io.github.d3vil_st.wheelhouse"
