// SPDX-License-Identifier: GPL-3.0-or-later

package gtk

import (
	"bytes"
	"os"
	"testing"
)

// TestTileIsPackaged: the app icon the GTK app embeds (icons/tile.svg) is
// the one the Flatpak and the snap install (packaging/linux), byte for
// byte; go:embed can't reach outside the package, hence the copy. No
// build tag: it runs without GTK too.
func TestTileIsPackaged(t *testing.T) {
	embedded, err := os.ReadFile("icons/tile.svg")
	if err != nil {
		t.Fatal(err)
	}
	packaged, err := os.ReadFile("../../../packaging/linux/io.github.d3vil_st.wheelhouse.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(embedded, packaged) {
		t.Error("internal/gui/gtk/icons/tile.svg differs from packaging/linux/io.github.d3vil_st.wheelhouse.svg: copy it over")
	}
}
