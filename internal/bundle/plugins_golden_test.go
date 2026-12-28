// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestBasePluginsGolden: a base recipe with plugins selected, applied to
// the stock inputs, gives the bundle bluewheel's build.py base --plugins
// builds byte for byte.
//
//	WHEELHOUSE_TEST_BASE_RECIPE   a base's --emit-recipe dir
//	WHEELHOUSE_TEST_BASE_BUNDLE   bluewheel's firmware-base*.mse of the same base
//	WHEELHOUSE_TEST_BASE_PLUGINS  that build's --plugins, as a base profile
//	                              ("base+lba48+bt+clicker+debug")
//	WHEELHOUSE_TEST_BASE_OFF      that build's --plugins-off, joined by "+" (optional):
//	                              kept switched off, the Plugins menu among --plugins
//	WHEELHOUSE_TEST_BASE_OSOS, WHEELHOUSE_TEST_BASE_MSE  the stock inputs
//	WHEELHOUSE_TEST_STOCK_OSOS_204_DEC  the 2.0.4 osos (the lba48 donor), for base+lba48
func TestBasePluginsGolden(t *testing.T) {
	dir, want := os.Getenv("WHEELHOUSE_TEST_BASE_RECIPE"), os.Getenv("WHEELHOUSE_TEST_BASE_BUNDLE")
	spec := os.Getenv("WHEELHOUSE_TEST_BASE_PLUGINS")
	ososPath, msePath := os.Getenv("WHEELHOUSE_TEST_BASE_OSOS"), os.Getenv("WHEELHOUSE_TEST_BASE_MSE")
	if dir == "" || want == "" || spec == "" || ososPath == "" || msePath == "" {
		t.Skip("set WHEELHOUSE_TEST_BASE_{RECIPE,BUNDLE,PLUGINS,OSOS,MSE}")
	}
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	lr, err := LoadRecipeDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lr.SelectSpec(spec); err != nil {
		t.Fatal(err)
	}
	if off := os.Getenv("WHEELHOUSE_TEST_BASE_OFF"); off != "" {
		var bits uint64
		for _, name := range strings.Split(off, "+") {
			p, ok := lr.Plugins.Plugin(name)
			if !ok {
				t.Fatalf("no plugin %s", name)
			}
			bits |= 1 << p.Bit
		}
		// bluewheel puts the switched-off plugins there too.
		if err := lr.SelectSpec(spec + "+" + off); err != nil {
			t.Fatal(err)
		}
		if kept, err := lr.KeepOff(bits); err != nil || strings.Join(kept, "+") != off {
			t.Fatalf("KeepOff: %v, %v", kept, err)
		}
	}
	var donor DonorBytes
	if fw, _, _ := lr.Donor(); fw != "" {
		donor = donorFrom(t, lr, read(os.Getenv(envStockOsos204)))
	}
	out, err := BuildBundleDonor(lr, read(ososPath), read(msePath), donor)
	if err != nil {
		t.Fatalf("BuildBundleDonor: %v", err)
	}
	ref := read(want)
	if !bytes.Equal(out, ref) {
		n := 0
		for n < len(out) && n < len(ref) && out[n] == ref[n] {
			n++
		}
		t.Fatalf("%s: bundle differs from bluewheel's at %#x (%d vs %d bytes); selected %v",
			lr.InstallName(), n, len(out), len(ref), lr.Selected)
	}
	t.Logf("%s: %d bytes, selected %v", lr.InstallName(), len(out), lr.Selected)
}
