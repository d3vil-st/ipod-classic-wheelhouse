// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"testing/fstest"
	"time"

	"github.com/klauspost/compress/zstd"
)

// ArchiveName is the file in the embedded recipe directory that holds
// every recipe: a tar of <firmware>/<profile>/{recipe.json, blobs},
// compressed with zstd over a window as large as the whole tar. The
// feature combinations share most of their bytes (a payload differs from
// its neighbour by a feature), so one long-range stream stores each
// shared run once: hundreds of recipes in little more than the space of a
// few.
const ArchiveName = "recipes.tar.zst"

// Pack writes the recipe tree in src (<firmware>/<profile>/...) as an
// archive. The output depends only on the files: entries in a fixed
// order, no times or owners. Files of the same name sit together (every
// payload.bin, then every recipe.json, ...), so the most alike are
// nearest.
func Pack(w io.Writer, src fs.FS) error {
	var files []string
	err := fs.WalkDir(src, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.Count(p, "/") == 2 {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool {
		a, b := files[i], files[j]
		if path.Base(a) != path.Base(b) {
			return path.Base(a) < path.Base(b)
		}
		return a < b
	})
	var tarball bytes.Buffer
	tw := tar.NewWriter(&tarball)
	for _, name := range files {
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)),
			ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	window := zstd.MinWindowSize
	for window < tarball.Len() && window < zstd.MaxWindowSize {
		window *= 2
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression),
		zstd.WithWindowSize(window), zstd.WithEncoderConcurrency(1), zstd.WithEncoderCRC(true))
	if err != nil {
		return err
	}
	defer enc.Close()
	_, err = w.Write(enc.EncodeAll(tarball.Bytes(), nil))
	return err
}

// maxArchiveBytes bounds what Unpack inflates and the window it takes (the tar of every recipe is ~300 MB:
// each one with the additional formats carries the DSP's programs, which the long window stores once).
const maxArchiveBytes = 512 << 20

// Unpack reads an archive written by Pack into memory.
func Unpack(archive []byte) (fs.FS, error) {
	dec, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(maxArchiveBytes),
		zstd.WithDecoderMaxWindow(maxArchiveBytes), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	tarball, err := dec.DecodeAll(archive, nil)
	if err != nil {
		return nil, fmt.Errorf("recipe archive: %w", err)
	}
	out := fstest.MapFS{}
	rd := bytes.NewReader(tarball)
	tr := tar.NewReader(rd)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("recipe archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || !fs.ValidPath(hdr.Name) || strings.Count(hdr.Name, "/") != 2 {
			return nil, fmt.Errorf("recipe archive: unexpected entry %q", hdr.Name)
		}
		// the file's bytes where they lie in the tar (no second copy of it): Next leaves the reader at them
		at := len(tarball) - rd.Len()
		if hdr.Size < 0 || int64(at)+hdr.Size > int64(len(tarball)) {
			return nil, fmt.Errorf("recipe archive: entry %q runs past the end", hdr.Name)
		}
		out[hdr.Name] = &fstest.MapFile{Data: tarball[at : at+int(hdr.Size) : at+int(hdr.Size)], Mode: 0o444}
	}
}

// openRecipes is the recipe tree in fsys: its archive unpacked, or fsys
// itself when it holds a plain tree (fixtures, development).
func openRecipes(fsys fs.FS) (fs.FS, error) {
	data, err := fs.ReadFile(fsys, ArchiveName)
	if errors.Is(err, fs.ErrNotExist) {
		return fsys, nil
	}
	if err != nil {
		return nil, err
	}
	return Unpack(data)
}
