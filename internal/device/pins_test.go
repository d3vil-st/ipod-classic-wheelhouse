// SPDX-License-Identifier: GPL-3.0-or-later

package device

import "testing"

// TestEmbeddedPins: every supported firmware has pins embedded from the
// bluewheel submodule, with the IPSW name derived from the MSE name.
func TestEmbeddedPins(t *testing.T) {
	t.Setenv("WHEELHOUSE_FIRMWARE_JSON", "")
	want := map[string]string{"2.0.4": "iPod_35.2.0.4.ipsw", "1.1.2": "iPod_24.1.1.2.ipsw",
		"2.0.1": "iPod_33.2.0.1.ipsw", "2.0.2": "iPod_35.2.0.2.ipsw", "2.0.3": "iPod_35.2.0.3.ipsw"}
	for fw, ipsw := range want {
		pins, err := PinsFor(fw)
		if err != nil {
			t.Fatalf("PinsFor(%s): %v", fw, err)
		}
		if pins.IPSWName != ipsw || pins.Firmware != fw || pins.MSESHA256 == "" || pins.OsosSHA256 == "" {
			t.Fatalf("PinsFor(%s) = %+v", fw, pins)
		}
	}
	for _, fw := range SupportedFirmwares {
		if _, err := PinsFor(fw); err != nil {
			t.Fatalf("supported firmware %s has no embedded pins: %v", fw, err)
		}
	}
	if _, err := PinsFor("9.9.9"); err == nil {
		t.Fatal("PinsFor accepted a firmware with no descriptor")
	}
}
