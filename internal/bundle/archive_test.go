// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/klauspost/compress/zstd"
)

func TestArchiveRoundTrip(t *testing.T) {
	shared := bytes.Repeat([]byte("payload code shared by every combination "), 4000)
	tree := fstest.MapFS{
		"README.md":                    {Data: []byte("not packed")},
		"2.0.4/bt/recipe.json":         {Data: []byte(`{"profile":"bt"}`)},
		"2.0.4/bt/payload.bin":         {Data: append(append([]byte{}, shared...), 1)},
		"2.0.4/bt+formats/recipe.json": {Data: []byte(`{"profile":"bt+formats"}`)},
		"2.0.4/bt+formats/payload.bin": {Data: append(append([]byte{}, shared...), 2)},
		"1.1.2/clicker/recipe.json":    {Data: []byte(`{}`)},
		"1.1.2/clicker/payload.bin":    {Data: []byte{3}},
		"1.1.2/clicker/stray/ignored":  {Data: []byte{4}},
	}
	var a, b bytes.Buffer
	if err := Pack(&a, tree); err != nil {
		t.Fatal(err)
	}
	if err := Pack(&b, tree); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("Pack is not deterministic")
	}
	// The two payloads share ~160 KB: stored once.
	if a.Len() > len(shared)/4 {
		t.Fatalf("archive is %d bytes for %d shared ones", a.Len(), len(shared))
	}
	back, err := openRecipes(fstest.MapFS{ArchiveName: {Data: a.Bytes()}})
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range tree {
		got, err := fs.ReadFile(back, name)
		switch name {
		case "README.md", "1.1.2/clicker/stray/ignored":
			if err == nil {
				t.Errorf("%s was packed", name)
			}
		default:
			if err != nil || !bytes.Equal(got, f.Data) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	withEmbedded(t, back)
	if ids := EmbeddedRecipes(); len(ids) != 3 {
		t.Fatalf("EmbeddedRecipes from the archive = %v", ids)
	}
}

func TestUnpackRejectsOddEntries(t *testing.T) {
	for _, name := range []string{"../2.0.4/bt/x", "2.0.4/x", "/etc/passwd"} {
		var tarball bytes.Buffer
		tw := tar.NewWriter(&tarball)
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 1})
		_, _ = tw.Write([]byte{0})
		_ = tw.Close()
		enc, _ := zstd.NewWriter(nil)
		if _, err := Unpack(enc.EncodeAll(tarball.Bytes(), nil)); err == nil {
			t.Errorf("entry %q accepted", name)
		}
	}
}

func TestOpenRecipesPlainTree(t *testing.T) {
	tree := fstest.MapFS{"2.0.4/bt/recipe.json": {Data: []byte("{}")}}
	got, err := openRecipes(tree)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(got, "2.0.4/bt/recipe.json"); err != nil {
		t.Fatal("a tree without an archive is used as it is")
	}
}
