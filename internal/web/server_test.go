// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain: run as the flow's command, this binary plays wheelhouse.
func TestMain(m *testing.M) {
	switch os.Getenv("WEB_TEST_FLOW") {
	case "":
		os.Exit(m.Run())
	case "erase": // asks, and repeats the answer
		os.Stdout.WriteString(`{"event":"confirm","kind":"erase-data","text":"?","choices":["fat32"]}` + "\n")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		os.Stdout.WriteString(`{"event":"info","text":"` + strings.TrimSpace(line) + `"}` + "\n" + `{"event":"done"}` + "\n")
	case "dies":
		os.Stderr.WriteString("wheelhouse: another one is using the iPod\n")
		os.Exit(1)
	}
	os.Exit(0)
}

func start(t *testing.T, flow string) (*Server, *httptest.Server, *http.Client) {
	t.Helper()
	s := New(Host{
		Status:    func() any { return map[string]any{"disk_mode": true, "dfu": false, "ipods_error": ""} },
		Identify:  func() any { return map[string]any{"model": "iPod classic"} },
		Firmwares: []string{"2.0.4"},
		Command: func(args ...string) *exec.Cmd {
			c := exec.Command(os.Args[0])
			c.Env = append(os.Environ(), "WEB_TEST_FLOW="+flow)
			return c
		},
		Screen: func(lines <-chan string, stop <-chan struct{}, frame func([]byte), say func(string, string)) {
			say("Connected", "")
			for {
				select {
				case l := <-lines:
					frame([]byte(l))
				case <-stop:
					return
				}
			}
		},
	})
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	r, err := c.Get(h.URL + "/?key=" + s.Key())
	if err != nil || r.StatusCode != 200 {
		t.Fatalf("with the key: %v %v", r, err)
	}
	page, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !bytes.Contains(page, []byte(`data-mode="live"`)) {
		t.Fatal("the page isn't live")
	}
	return s, h, c
}

func post(t *testing.T, c *http.Client, url, body string) int {
	t.Helper()
	r, err := c.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

func TestKey(t *testing.T) {
	_, h, c := start(t, "")
	for _, path := range []string{"/", "/?key=wrong", "/app.js", "/api/info", "/api/events"} {
		r, err := http.Get(h.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("%s without the key: %s", path, r.Status)
		}
	}
	q, _ := http.NewRequest("POST", h.URL+"/api/flow", strings.NewReader(`{"flow":"restore"}`))
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("Origin", "https://example.com")
	if r, err := c.Do(q); err != nil || r.StatusCode != http.StatusForbidden {
		t.Errorf("from another site: %v %v", r, err)
	}
	if r, err := c.Post(h.URL+"/api/flow", "text/plain", strings.NewReader(`{"flow":"restore"}`)); err != nil ||
		r.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("a form's post: %v %v", r, err)
	}
}

func TestFlowArgs(t *testing.T) {
	fws := []string{"2.0.4"}
	for _, c := range []struct {
		q    flowRequest
		want string // "": refused
	}{
		{flowRequest{Flow: "install", Firmware: "2.0.4", Profile: "bt+clicker"}, "install --json --yes --fw 2.0.4 --profile bt+clicker"},
		{flowRequest{Flow: "install", Firmware: "2.0.4", Profile: "core", Freebooted: true}, "install --json --yes --fw 2.0.4 --profile core"},
		{flowRequest{Flow: "update", Firmware: "2.0.4", Profile: "core", Freebooted: true}, "update --json --yes --fw 2.0.4 --profile core --freebooted"},
		{flowRequest{Flow: "restore", Firmware: "--pins=x"}, "restore --json --yes"},
		{flowRequest{Flow: "partition"}, "partition --json"},
		{flowRequest{Flow: "install", Firmware: "9", Profile: "core"}, ""},
		{flowRequest{Flow: "install", Firmware: "2.0.4", Profile: "--erase-data"}, ""},
		{flowRequest{Flow: "install", Firmware: "2.0.4", Profile: "../x"}, ""},
		{flowRequest{Flow: "uninstall"}, ""},
	} {
		got, err := c.q.args(fws)
		if (err != nil) != (c.want == "") || strings.Join(got, " ") != c.want {
			t.Errorf("%+v: %q, %v; want %q", c.q, got, err, c.want)
		}
	}
}

// events reads a page's events up to the one that has until in it.
func events(t *testing.T, c *http.Client, url, until string) []string {
	t.Helper()
	r, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	got := make(chan []string, 1)
	go func() {
		var all []string
		sc := bufio.NewScanner(r.Body)
		for sc.Scan() {
			if m, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				all = append(all, m)
				if strings.Contains(m, until) {
					break
				}
			}
		}
		got <- all
	}()
	select {
	case all := <-got:
		return all
	case <-time.After(10 * time.Second):
		t.Fatalf("no event with %q", until)
		return nil
	}
}

func TestFlow(t *testing.T) {
	s, h, c := start(t, "erase")
	if code := post(t, c, h.URL+"/api/flow", `{"flow":"install","firmware":"2.0.4","profile":"bt"}`); code != 204 {
		t.Fatalf("start: %d", code)
	}
	if got := events(t, c, h.URL+"/api/events", `"confirm"`); !strings.Contains(got[0], `"flow":"install"`) {
		t.Fatalf("events %q", got)
	}
	if code := post(t, c, h.URL+"/api/flow", `{"flow":"restore"}`); code != http.StatusConflict {
		t.Fatalf("a second flow: %d", code)
	}
	if code := post(t, c, h.URL+"/api/answer", `{"erase":true,"filesystem":"rm -rf"}`); code != 400 {
		t.Fatalf("a filesystem that isn't: %d", code)
	}
	if code := post(t, c, h.URL+"/api/answer", `{"erase":true,"filesystem":"fat32"}`); code != 204 {
		t.Fatalf("answer: %d", code)
	}
	// A page opened now sees all of it.
	got := events(t, c, h.URL+"/api/events", `"done"`)
	if !slices.ContainsFunc(got, func(m string) bool { return strings.Contains(m, "erase-data fat32") }) {
		t.Fatalf("the answer didn't arrive: %q", got)
	}
	s.Finish(func() { t.Error("waiting for a flow that ended") })
}

func TestFlowDies(t *testing.T) {
	_, h, c := start(t, "dies")
	post(t, c, h.URL+"/api/flow", `{"flow":"restore"}`)
	got := events(t, c, h.URL+"/api/events", `"error"`)
	if m := got[len(got)-1]; !strings.Contains(m, "another one is using the iPod") {
		t.Fatalf("the end: %s", m)
	}
}

func TestStateAndScreen(t *testing.T) {
	s, h, c := start(t, "")
	stop := make(chan struct{})
	defer close(stop)
	go s.Watch(stop)
	if got := events(t, c, h.URL+"/api/events", `"state"`); !strings.Contains(got[0], "iPod classic") {
		t.Fatalf("state: %q", got)
	}
	if code := post(t, c, h.URL+"/api/input", `{"lines":["wheel 4"]}`); code != http.StatusConflict {
		t.Fatalf("input with no screen: %d", code)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		r, err := c.Post(h.URL+"/api/input", "application/json", strings.NewReader(`{"lines":["wheel 4"]}`))
		if err == nil {
			r.Body.Close()
		}
	}()
	events(t, c, h.URL+"/api/screen", `"frame"`)
}
