// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

// downloadFile GETs url into dest in one streamed write. No resume
// support today — if a previous partial download is present the caller
// should delete it first. Timeouts left to the http.Client default; a
// 90 MB IPSW is the typical workload, which finishes well under the
// default's generosity.
func downloadFile(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("create %s: %w", tmp, err)
	}
	if _, err := io.Copy(f, abortReader{resp.Body}); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}
