// SPDX-License-Identifier: GPL-3.0-or-later

package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		tag, current string
		want         bool
	}{
		{"v0.1.5", "0.1.4", true},
		{"v0.2.0", "0.1.9", true},
		{"v1.0.0", "0.9.9", true},
		{"v0.1.4", "0.1.4", false},
		{"v0.1.4", "0.1.5", false},
		{"v0.1.4", "0.1.4-4-g58e11d7", false},       // a build past the release
		{"v0.1.4", "0.1.4-4-g58e11d7-dirty", false}, // with local changes
		{"v0.1.5", "0.1.4-4-g58e11d7", true},
		{"v0.2.0", "0.2.0-rc1", true}, // the release after its pre-release
		{"v0.2.0", "0.2.0-rc1-3-gabcdef0", true},
		{"v0.2.0-rc2", "0.1.0", false}, // pre-releases aren't offered
		{"v0.2.0", "0.0.0-dev+abc1234", false},
		{"nonsense", "0.1.4", false},
	} {
		if got := Newer(c.tag, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.tag, c.current, got, c.want)
		}
	}
}

func serve(t *testing.T, status int, body string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent")
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	old := api
	api = srv.URL
	t.Cleanup(func() { api = old })
}

func TestCheck(t *testing.T) {
	serve(t, 200, `{"tag_name":"v0.2.0","html_url":"https://github.com/d3vil-st/ipod-classic-wheelhouse/releases/tag/v0.2.0"}`)
	r, ok := Check(context.Background(), "0.1.4")
	if !ok || r.Version != "0.2.0" || r.URL != "https://github.com/d3vil-st/ipod-classic-wheelhouse/releases/tag/v0.2.0" {
		t.Fatalf("Check = %+v, %v", r, ok)
	}
	if _, ok := Check(context.Background(), "0.2.0"); ok {
		t.Error("the same version is not an update")
	}
	t.Setenv("WHEELHOUSE_NO_UPDATE_CHECK", "1")
	if _, ok := Check(context.Background(), "0.1.4"); ok {
		t.Error("WHEELHOUSE_NO_UPDATE_CHECK=1 still checked")
	}
}

// TestQuiet: a private repository (404), an error, junk, a page that isn't
// GitHub's, or a pre-release report nothing.
func TestQuiet(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
	}{
		{404, `{"message":"Not Found"}`},
		{403, `{"message":"API rate limit exceeded"}`},
		{200, `not json`},
		{200, `{"tag_name":"v9.9.9","html_url":"https://example.com/evil"}`},
		{200, `{"tag_name":"v9.9.9","html_url":"https://github.com/x","prerelease":true}`},
	} {
		serve(t, c.status, c.body)
		if r, ok := Check(context.Background(), "0.1.4"); ok {
			t.Errorf("%d %s: reported %+v", c.status, c.body, r)
		}
	}
}
