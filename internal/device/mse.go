// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"fmt"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// MSETrailerSize is the fixed-size trailer that follows every live MSE
// component (between the directory-reported end and the next component
// — bluewheel's extract_from_mse carries it by default, so wInd3x-style
// `mse extract` output round-trips).
const MSETrailerSize = 0x1000

// ExtractFromMSE returns the named component (osos / aupd / rsrc /
// hash) out of an MSE. When withTrailer is true the returned slice is
// length + MSETrailerSize (what wInd3x's `mse extract` writes); false
// returns only the directory-reported length.
func ExtractFromMSE(mse []byte, name string, withTrailer bool) ([]byte, error) {
	comps, err := bundle.Components(mse)
	if err != nil {
		return nil, fmt.Errorf("MSE: %w", err)
	}
	for _, c := range comps {
		if c.Name == name {
			take := int(c.Length)
			if withTrailer {
				take += MSETrailerSize
			}
			end := int(c.Offset) + take
			if end > len(mse) {
				return nil, fmt.Errorf("MSE: truncated at %q (want %d bytes at offset %#x)",
					name, take, c.Offset)
			}
			out := make([]byte, take)
			copy(out, mse[int(c.Offset):end])
			return out, nil
		}
	}
	return nil, fmt.Errorf("MSE has no %q component", name)
}
