// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/third_party"
)

// FirmwarePins is the subset of bluewheel's firmware/<fw>/firmware.json
// the device layer uses to identify and gate IPSW/MSE/osos inputs.
// Everything else in firmware.json (resource bank layout, relocator
// tail, settings resource IDs) lives in the recipe and is handled by
// internal/bundle.
type FirmwarePins struct {
	Firmware           string // e.g. "2.0.4"; set by PinsFor
	IPSWName           string // e.g. "iPod_35.2.0.4.ipsw"; set by PinsFor
	MSEName            string // IPSW entry name — e.g. "Firmware-35.9.0.4"
	MSEBytes           int64
	MSESHA256          string
	OsosBytes          int64 // decrypted osos.bin (what wInd3x would write)
	OsosSHA256         string
	OsosEncryptedBytes int64 // from the MSE, without the 0x1000 trailer
	OsosEncryptedSHA   string
}

type firmwareJSON struct {
	MSE struct {
		Name   string `json:"name"`
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"mse"`
	Osos struct {
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"osos"`
	OsosEncrypted struct {
		Bytes  int64  `json:"bytes"`
		SHA256 string `json:"sha256"`
	} `json:"osos_encrypted"`
}

// PinsFor returns the pins for firmware fw: from $WHEELHOUSE_FIRMWARE_JSON
// when set (a development override), else the descriptor embedded from
// the bluewheel submodule.
func PinsFor(fw string) (*FirmwarePins, error) {
	var pins *FirmwarePins
	var err error
	if override := os.Getenv("WHEELHOUSE_FIRMWARE_JSON"); override != "" {
		pins, err = LoadFirmwarePins(override)
	} else {
		var raw []byte
		raw, err = fs.ReadFile(thirdparty.BluewheelFirmware,
			path.Join("bluewheel/firmware", fw, "firmware.json"))
		if err != nil {
			return nil, fmt.Errorf("no embedded pins for firmware %s: %w", fw, err)
		}
		pins, err = ParseFirmwarePins(raw)
	}
	if err != nil {
		return nil, err
	}
	pins.Firmware = fw
	// "Firmware-<family>.<...>" names the updater family the IPSW is for.
	family, _, ok := strings.Cut(strings.TrimPrefix(pins.MSEName, "Firmware-"), ".")
	if !ok || family == "" || !strings.HasPrefix(pins.MSEName, "Firmware-") {
		return nil, fmt.Errorf("firmware %s: unexpected MSE name %q", fw, pins.MSEName)
	}
	pins.IPSWName = "iPod_" + family + "." + fw + ".ipsw"
	return pins, nil
}

// LoadFirmwarePins reads bluewheel's firmware/<fw>/firmware.json and
// returns the pins subset.
func LoadFirmwarePins(path string) (*FirmwarePins, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("firmware.json: %w", err)
	}
	return ParseFirmwarePins(raw)
}

// ParseFirmwarePins is LoadFirmwarePins over the file's bytes.
func ParseFirmwarePins(raw []byte) (*FirmwarePins, error) {
	var fj firmwareJSON
	if err := json.Unmarshal(raw, &fj); err != nil {
		return nil, fmt.Errorf("firmware.json: %w", err)
	}
	if fj.MSE.Name == "" || fj.MSE.SHA256 == "" || fj.Osos.SHA256 == "" {
		return nil, fmt.Errorf("firmware.json: missing required pins (mse, osos)")
	}
	return &FirmwarePins{
		MSEName:            fj.MSE.Name,
		MSEBytes:           fj.MSE.Bytes,
		MSESHA256:          fj.MSE.SHA256,
		OsosBytes:          fj.Osos.Bytes,
		OsosSHA256:         fj.Osos.SHA256,
		OsosEncryptedBytes: fj.OsosEncrypted.Bytes,
		OsosEncryptedSHA:   fj.OsosEncrypted.SHA256,
	}, nil
}

// VerifyBytes refuses on size or sha256 mismatch against the pin.
func VerifyBytes(label string, data []byte, wantBytes int64, wantSHA string) error {
	if wantBytes > 0 && int64(len(data)) != wantBytes {
		return fmt.Errorf("%s: %d bytes; pin says %d", label, len(data), wantBytes)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != wantSHA {
		return fmt.Errorf("%s: sha256 %s; pin says %s", label, got, wantSHA)
	}
	return nil
}
