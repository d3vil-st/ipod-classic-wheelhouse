// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// withEmbedded swaps the embedded recipe tree for the test's own.
func withEmbedded(t *testing.T, fsys fs.FS) {
	t.Helper()
	prev := embeddedRecipes
	embeddedRecipes = fsys
	t.Cleanup(func() { embeddedRecipes = prev })
}

func TestEmbeddedRecipesListsOnlyRecipeDirs(t *testing.T) {
	withEmbedded(t, fstest.MapFS{
		"README.md":                   {Data: []byte("x")},
		"2.0.4/full/recipe.json":      {Data: []byte("{}")},
		"2.0.4/albumyear/recipe.json": {Data: []byte("{}")},
		"2.0.4/empty/payload.bin":     {Data: []byte("x")},
	})
	got := EmbeddedRecipes()
	want := []RecipeID{{"2.0.4", "albumyear"}, {"2.0.4", "full"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("EmbeddedRecipes = %v, want %v", got, want)
	}
}

func TestLoadEmbeddedMissing(t *testing.T) {
	withEmbedded(t, fstest.MapFS{"README.md": {Data: []byte("x")}})
	_, err := LoadEmbedded("2.0.4", "full")
	if !errors.Is(err, ErrNoEmbeddedRecipe) {
		t.Fatalf("want ErrNoEmbeddedRecipe, got %v", err)
	}
	if _, err := Build("2.0.4", "full", nil, nil, nil); !errors.Is(err, ErrNoEmbeddedRecipe) {
		t.Fatalf("Build: want ErrNoEmbeddedRecipe, got %v", err)
	}
}

func TestLoadRecipeFSRejectsBlobPaths(t *testing.T) {
	for _, blob := range []string{"../payload.bin", "sub/payload.bin", "/etc/passwd", ""} {
		raw, _ := json.Marshal(map[string]any{
			"schema":  RecipeSchemaV1,
			"payload": map[string]any{"blob": blob, "size": 1},
		})
		fsys := fstest.MapFS{"r/recipe.json": {Data: raw}, "payload.bin": {Data: []byte{0}},
			"r/sub/payload.bin": {Data: []byte{0}}}
		if _, err := LoadRecipeFS(fsys, "r"); err == nil {
			t.Fatalf("blob %q accepted", blob)
		}
	}
}

// realRecipe returns the device-tested full/2.0.4 recipe dir and the stock
// inputs, or skips (same env as make bundle-golden-test).
func realRecipe(t *testing.T) (dir string, osos, mse []byte) {
	t.Helper()
	root := os.Getenv(envBluewheelRoot)
	ososPath, msePath := os.Getenv(envStockOsos204), os.Getenv(envStockMSE)
	if root == "" || ososPath == "" || msePath == "" {
		t.Skipf("set %s, %s, %s", envBluewheelRoot, envStockOsos204, envStockMSE)
	}
	dir = filepath.Join(root, "build", "2.0.4", "full")
	var err error
	if osos, err = os.ReadFile(ososPath); err != nil {
		t.Fatal(err)
	}
	if mse, err = os.ReadFile(msePath); err != nil {
		t.Fatal(err)
	}
	return dir, osos, mse
}

// recipeTree copies a recipe dir's files into a MapFS at <fw>/<profile>,
// letting edit rewrite recipe.json first.
func recipeTree(t *testing.T, dir, at string, edit func(map[string]any)) fstest.MapFS {
	t.Helper()
	lr, err := LoadRecipeDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	tree := fstest.MapFS{}
	for _, name := range lr.Files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if name == "recipe.json" && edit != nil {
			var doc map[string]any
			if err := json.Unmarshal(data, &doc); err != nil {
				t.Fatal(err)
			}
			edit(doc)
			if data, err = json.Marshal(doc); err != nil {
				t.Fatal(err)
			}
		}
		tree[at+"/"+name] = &fstest.MapFile{Data: data}
	}
	return tree
}

func TestBuildEmbeddedFull2_0_4Golden(t *testing.T) {
	dir, osos, mse := realRecipe(t)
	withEmbedded(t, recipeTree(t, dir, "2.0.4/full", nil))
	out, err := Build("2.0.4", "full", osos, mse, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sum := sha256.Sum256(out)
	if got := hex.EncodeToString(sum[:]); got != helpFullGoldenSHA {
		t.Fatalf("bundle sha256 %s, want %s", got, helpFullGoldenSHA)
	}
}

func TestLoadEmbeddedFailsClosed(t *testing.T) {
	dir, _, _ := realRecipe(t)
	// "full" is the set of every feature; its recipe lives under that name.
	full, err := Features().Resolve("2.0.4", "full")
	if err != nil {
		t.Fatal(err)
	}
	named := func(edit func(map[string]any)) func(map[string]any) {
		return func(d map[string]any) {
			d["profile"] = full
			edit(d)
		}
	}
	cases := map[string]struct {
		at   string
		edit func(map[string]any)
		want string
	}{
		"wrong slot": {"2.0.4/albumyear", nil, "describes"},
		"unpinned golden": {"2.0.4/" + full, named(func(d map[string]any) {
			d["goldens"].(map[string]any)["firmware_mse_sha256"] = ""
		}), "does not pin"},
		"unpinned input": {"2.0.4/" + full, named(func(d map[string]any) {
			d["inputs"].(map[string]any)["osos_sha256"] = ""
		}), "does not pin"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			withEmbedded(t, recipeTree(t, dir, c.at, c.edit))
			id := strings.SplitN(c.at, "/", 2)
			_, err := LoadEmbedded(id[0], id[1])
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

// TestEmbeddedRecipesApply applies every recipe embedded in this build to
// the stock inputs for its firmware, given as
// WHEELHOUSE_TEST_STOCK_OSOS_<fw> / WHEELHOUSE_TEST_STOCK_MSE_<fw> (fw
// without dots, e.g. _112; the iPod with video's 1.3:
// WHEELHOUSE_TEST_STOCK_OSOS_13 / WHEELHOUSE_TEST_STOCK_RSRC_13, Apple's
// osos and rsrc images). Build and ApplyPP hash-gate the inputs and both
// goldens, so passing means the binary would produce the recipe's tested
// bundle (or osos and rsrc).
// sharedInputs reads each stock file once for every subtest of
// TestEmbeddedRecipesApply (Build and ApplyPP copy what they change, so the
// bytes are shared read-only; checkUnchanged proves it), instead of ~105 MB
// per recipe.
type sharedInputs struct {
	mu     sync.Mutex
	files  map[string][]byte
	sums   map[string][32]byte
	stocks map[string]*Stock
}

func (s *sharedInputs) read(t *testing.T, path string) []byte {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if data, ok := s.files[path]; ok {
		return data
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s.files[path], s.sums[path] = data, sha256.Sum256(data)
	return data
}

// stock is the firmware's Stock, hashed once for every recipe on it.
func (s *sharedInputs) stock(t *testing.T, ososPath, msePath string) *Stock {
	t.Helper()
	osos, mse := s.read(t, ososPath), s.read(t, msePath)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ososPath + "\x00" + msePath
	if st, ok := s.stocks[key]; ok {
		return st
	}
	st := NewStock(osos, mse)
	s.stocks[key] = st
	return st
}

func (s *sharedInputs) checkUnchanged(t *testing.T) {
	for path, data := range s.files {
		if sha256.Sum256(data) != s.sums[path] {
			t.Errorf("%s: a recipe's build changed the shared stock bytes", path)
		}
	}
}

// auditSample is WHEELHOUSE_AUDIT_SAMPLE: audit that many recipes per
// firmware, spread evenly over the sorted list (development); 0, unset: all
// of them (a release).
func auditSample(ids []RecipeID) []RecipeID {
	n, _ := strconv.Atoi(os.Getenv("WHEELHOUSE_AUDIT_SAMPLE"))
	if n <= 0 {
		return ids
	}
	byFw := map[string][]RecipeID{}
	var order []string
	for _, id := range ids {
		if byFw[id.Firmware] == nil {
			order = append(order, id.Firmware)
		}
		byFw[id.Firmware] = append(byFw[id.Firmware], id)
	}
	var out []RecipeID
	for _, fw := range order {
		list := byFw[fw]
		if n >= len(list) {
			out = append(out, list...)
			continue
		}
		for i := 0; i < n; i++ {
			out = append(out, list[i*len(list)/n])
		}
	}
	return out
}

func TestEmbeddedRecipesApply(t *testing.T) {
	ran := 0
	inputs := &sharedInputs{files: map[string][]byte{}, sums: map[string][32]byte{}, stocks: map[string]*Stock{}}
	t.Cleanup(func() { inputs.checkUnchanged(t) }) // after every parallel subtest
	for _, id := range auditSample(EmbeddedRecipes()) {
		suffix := strings.ReplaceAll(id.Firmware, ".", "")
		ososPath := os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_" + suffix)
		msePath := os.Getenv("WHEELHOUSE_TEST_STOCK_MSE_" + suffix)
		rsrcPath := os.Getenv("WHEELHOUSE_TEST_STOCK_RSRC_" + suffix)
		if ososPath == "" || (msePath == "" && rsrcPath == "") {
			continue
		}
		t.Run(id.String(), func(t *testing.T) {
			t.Parallel() // one per core
			osos := inputs.read(t, ososPath)
			lr, err := LoadEmbedded(id.Firmware, id.Profile)
			if err != nil {
				t.Fatal(err)
			}
			if lr.IsPP() {
				if rsrcPath == "" {
					t.Skipf("%s: set WHEELHOUSE_TEST_STOCK_RSRC_%s", id, suffix)
				}
				if _, err := ApplyPP(lr, osos, inputs.read(t, rsrcPath)); err != nil {
					t.Fatalf("ApplyPP: %v", err)
				}
				return
			}
			if msePath == "" {
				t.Skipf("%s: set WHEELHOUSE_TEST_STOCK_MSE_%s", id, suffix)
			}
			stock := inputs.stock(t, ososPath, msePath)
			var donor DonorBytes
			if dfw, _, _ := lr.Donor(); dfw != "" {
				p := os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_" + strings.ReplaceAll(dfw, ".", ""))
				if p == "" {
					t.Skipf("%s needs donor %s: set WHEELHOUSE_TEST_STOCK_OSOS_%s", id, dfw,
						strings.ReplaceAll(dfw, ".", ""))
				}
				donor = donorFrom(t, lr, inputs.read(t, p))
			}
			if _, err := BuildStock(id.Firmware, id.Profile, stock, donor); err != nil {
				t.Fatalf("Build: %v", err)
			}
		})
		ran++
	}
	if ran == 0 {
		t.Skip("no embedded recipe with WHEELHOUSE_TEST_STOCK_{OSOS,MSE,RSRC}_<fw> set")
	}
}
