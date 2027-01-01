// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"strings"
)

// ExtractMSEFromIPSW pulls the named Firmware-* file out of the IPSW
// zip and returns its bytes. IPSW entries live under various prefixes
// (just "Firmware/", or none) across firmwares, so either the exact
// name or any path-suffix equal to it matches.
func ExtractMSEFromIPSW(ipswPath, mseName string) ([]byte, error) {
	zr, err := zip.OpenReader(ipswPath)
	if err != nil {
		return nil, fmt.Errorf("IPSW: open %s: %w", ipswPath, err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == mseName || strings.HasSuffix(f.Name, "/"+mseName) {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("IPSW: open %q: %w", f.Name, err)
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, fmt.Errorf("IPSW: read %q: %w", f.Name, err)
			}
			return data, nil
		}
	}
	names := make([]string, len(zr.File))
	for i, f := range zr.File {
		names[i] = f.Name
	}
	return nil, fmt.Errorf("IPSW: %q not in %s (entries: %s)",
		mseName, ipswPath, strings.Join(names, ", "))
}

// DownloadIPSW fetches the Classic IPSW for fw to dest, resuming if a
// partial file is present. Returns dest. Raises if the firmware has no
// catalogued URL.
//
// Kept intentionally simple — it is not called in tests. Live-device
// runs hit the network; leave an already-downloaded IPSW in place to
// skip this.
func DownloadIPSW(fw, dest string) error {
	url, ok := ClassicIPSWURLs[fw]
	if !ok {
		return fmt.Errorf("IPSW: no URL catalogued for Classic %s", fw)
	}
	if info, err := os.Stat(dest); err == nil && info.Size() > 0 {
		return nil
	}
	return downloadFile(url, dest)
}

// ClassicIPSWURLs lists Apple's public CDN entries for the supported
// firmwares. Each download is checked against the pinned MSE before use.
var ClassicIPSWURLs = map[string]string{
	// iPod_24.1.1.2.ipsw: 60,444,886 B, SHA1 797fae12a97442a82fc5b078228c821bfdd1ffed;
	// MSE Firmware-24.9.1.2 matches bluewheel's pin.
	"1.1.2": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-4306.20080430.Gtr54/iPod_24.1.1.2.ipsw",
	// iPod_33.2.0.1.ipsw: 61,032,316 B, SHA1 0d4957f703464b64899d036d9d3ca7bcd6978030;
	// MSE Firmware-33.9.0.1 matches bluewheel's pin.
	"2.0.1": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-5740.20081111.ZaU7Y/iPod_33.2.0.1.ipsw",
	// iPod_35.2.0.2.ipsw: 61,033,067 B, SHA1 5a7ab72fd7e299118bb0f25adfea1ad4808e1f0a;
	// MSE Firmware-35.9.0.2 matches bluewheel's pin.
	"2.0.2": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-6797.20090909.3uTfE/iPod_35.2.0.2.ipsw",
	// iPod_35.2.0.3.ipsw: 61,092,301 B, SHA1 ffad768f2f9d5cbc05b0f823fa8eaa74b6369270;
	// MSE Firmware-35.9.0.3 matches bluewheel's pin.
	"2.0.3": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-7155.20090925.Ju879/iPod_35.2.0.3.ipsw",
	"2.0.4": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"061-7299.20091217.Bghyt/iPod_35.2.0.4.ipsw",
	// iPod_38.2.0.5.ipsw: 63,515,008 B, SHA1 19aecc92ef08d059d77c608d46ac2aaa99c58f2d;
	// MSE Firmware-38.9.0.5 matches bluewheel's pin.
	"2.0.5": "https://secure-appldnld.apple.com/iPod/SBML/osx/bundles/" +
		"041-8552.20121203.Bile3/iPod_38.2.0.5.ipsw",
}
