// SPDX-License-Identifier: GPL-3.0-or-later

// Package web is wheelhouse's front end in a browser (`wheelhouse web`): a
// page (assets/) and the small HTTP API it uses. The iPod is connected to
// the computer this runs on; the browser can be on any other. The flows run
// as wheelhouse's own commands with --json, as the macOS app runs them, so a
// browser that goes away doesn't stop one, and one that comes back sees it
// from its start.
//
// The same page with its pretend iPod (assets/demo.js) is on the homepage,
// with no server at all.
package web

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed assets
var assets embed.FS

// Assets are the page's files.
func Assets() fs.FS {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(err)
	}
	return sub
}

// Host is what the server needs from wheelhouse.
type Host struct {
	Status   func() any // `wheelhouse status`, and what it is about the iPod:
	Identify func() any // `wheelhouse identify --json`; nil: nothing read
	About    any        // `wheelhouse version --json`
	Features any        // `wheelhouse features`
	// Command is wheelhouse run with args.
	Command func(args ...string) *exec.Cmd
	// Firmwares are those a flow may be asked for.
	Firmwares []string
	// Screen runs an iPod Screen session until stop closes: frame gets PNG
	// pictures, say the states; lines are `remote serve`'s input lines.
	Screen func(lines <-chan string, stop <-chan struct{}, frame func(png []byte), say func(screen, caption string))
	// Demo: the page plays with its own pretend iPod and asks nothing.
	Demo bool
}

// Server is the page and its API.
type Server struct {
	host Host
	key  string // what a browser must know (the address printed has it)

	mu      sync.Mutex
	subs    map[chan []byte]bool // the open pages
	state   []byte               // the last state event
	flow    *running             // the flow running, or the last one
	history [][]byte             // its events
	screen  *screen
}

type running struct {
	stdin io.WriteCloser
	ended bool
	done  chan struct{}
}

// New is a server with a new key.
func New(h Host) *Server {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return &Server{host: h, key: base64.RawURLEncoding.EncodeToString(b), subs: map[chan []byte]bool{}}
}

// Key is the secret in the address to open: http://host:port/?key=...
func (s *Server) Key() string { return s.key }

const cookie = "wheelhouse"

// Handler serves the page. Nothing is answered without the key, which the
// first visit turns into a cookie: this page can erase an iPod, so neither
// other people on the network nor other sites open in the browser may use it.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	files := http.FileServerFS(Assets())
	mux.HandleFunc("GET /{$}", s.index)
	mux.Handle("GET /", files)
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"about": s.host.About, "features": s.host.Features})
	})
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/screen", s.watchScreen)
	mux.HandleFunc("POST /api/flow", s.startFlow)
	mux.HandleFunc("POST /api/answer", s.answer)
	mux.HandleFunc("POST /api/stop", func(w http.ResponseWriter, _ *http.Request) { s.toFlow(w, "abort") })
	mux.HandleFunc("POST /api/input", s.input)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		if s.right(r.URL.Query().Get("key")) && r.URL.Path == "/" {
			http.SetCookie(w, &http.Cookie{Name: cookie, Value: s.key, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		c, err := r.Cookie(cookie)
		if err != nil || !s.right(c.Value) || !sameOrigin(r) {
			http.Error(w, "Open the address WheelHouse printed where it was started: it has a key in it.",
				http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) right(key string) bool {
	return subtle.ConstantTimeCompare([]byte(key), []byte(s.key)) == 1
}

// sameOrigin: a request another site makes the browser send is refused
// (the cookie doesn't go with one either: SameSite).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	page, err := fs.ReadFile(Assets(), "index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	mode := "live"
	if s.host.Demo {
		mode = "demo"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, strings.Replace(string(page), `data-mode="demo"`, `data-mode="`+mode+`"`, 1))
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func body(w http.ResponseWriter, r *http.Request, v any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "not JSON", http.StatusUnsupportedMediaType)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		http.Error(w, "not JSON: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// --- events ----------------------------------------------------------------

// stream sends ch's messages as server-sent events until the browser goes.
func stream(w http.ResponseWriter, r *http.Request, first [][]byte, ch <-chan []byte) {
	f, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, m := range first {
		fmt.Fprintf(w, "data: %s\n\n", m)
	}
	f.Flush()
	alive := time.NewTicker(15 * time.Second)
	defer alive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case m, open := <-ch:
			if !open {
				return // behind: the browser connects again and starts afresh
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", m); err != nil {
				return
			}
		case <-alive.C:
			io.WriteString(w, ": alive\n\n")
		}
		f.Flush()
	}
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	ch := make(chan []byte, 512)
	s.mu.Lock()
	s.subs[ch] = true
	first := [][]byte{}
	if s.state != nil {
		first = append(first, s.state)
	}
	first = append(first, s.history...)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}()
	stream(w, r, first, ch)
}

// tell sends a message to every open page; one that doesn't keep up is
// dropped (it connects again). Called with mu held.
func (s *Server) tell(m []byte) {
	for ch := range s.subs {
		select {
		case ch <- m:
		default:
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// Watch tells the pages about the iPod until stop closes: every second while
// a page is open and no flow runs (the flow owns the iPod).
func (s *Server) Watch(stop <-chan struct{}) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var ipod any // read once per connection
	for {
		s.mu.Lock()
		busy := s.flow != nil && !s.flow.ended
		watched := len(s.subs) > 0
		s.mu.Unlock()
		if busy {
			ipod = nil // it restarts: read again afterwards
		} else if watched {
			status := s.host.Status()
			if m, ok := status.(map[string]any); ok && m["disk_mode"] == true && m["dfu"] != true && m["ipods_error"] == "" {
				if ipod == nil {
					ipod = s.host.Identify()
				}
			} else {
				ipod = nil
			}
			state, err := json.Marshal(map[string]any{"event": "state", "status": status, "ipod": ipod})
			s.mu.Lock()
			if err == nil && string(state) != string(s.state) {
				s.state = state
				s.tell(state)
			}
			s.mu.Unlock()
		}
		select {
		case <-stop:
			return
		case <-tick.C:
		}
	}
}

// --- the flows ---------------------------------------------------------------

type flowRequest struct {
	Flow       string `json:"flow"` // install, update, restore, partition
	Firmware   string `json:"firmware"`
	Profile    string `json:"profile"`
	Freebooted bool   `json:"freebooted"`
}

var profileName = regexp.MustCompile(`^[a-z0-9]+(\+[a-z0-9]+)*$`)

// args is the command for a request, or an error: nothing a browser sends
// reaches a command line unchecked.
func (q flowRequest) args(firmwares []string) ([]string, error) {
	switch q.Flow {
	case "restore":
		return []string{"restore", "--json", "--yes"}, nil
	case "partition":
		return []string{"partition", "--json"}, nil
	case "install", "update":
		if !slices.Contains(firmwares, q.Firmware) {
			return nil, fmt.Errorf("no firmware %q", q.Firmware)
		}
		if !profileName.MatchString(q.Profile) {
			return nil, fmt.Errorf("no profile %q", q.Profile)
		}
		args := []string{q.Flow, "--json", "--yes", "--fw", q.Firmware, "--profile", q.Profile}
		if q.Flow == "update" && q.Freebooted {
			args = append(args, "--freebooted")
		}
		return args, nil
	}
	return nil, fmt.Errorf("no flow %q", q.Flow)
}

func (s *Server) startFlow(w http.ResponseWriter, r *http.Request) {
	var q flowRequest
	if !body(w, r, &q) {
		return
	}
	args, err := q.args(s.host.Firmwares)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow != nil && !s.flow.ended {
		http.Error(w, "WheelHouse is already working on the iPod.", http.StatusConflict)
		return
	}
	cmd := s.host.Command(args...)
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	var complaint strings.Builder
	cmd.Stderr = &complaint
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	run := &running{stdin: stdin, done: make(chan struct{})}
	s.flow, s.history = run, nil
	start, _ := json.Marshal(map[string]any{"event": "start", "flow": q.Flow, "id": time.Now().UnixMilli()})
	s.record(start)
	go func() {
		defer close(run.done)
		closed := false
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var e struct{ Event string }
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			last := e.Event == "done" || e.Event == "error"
			s.mu.Lock()
			if last {
				closed, run.ended = true, true
			}
			s.record(slices.Clone(sc.Bytes()))
			s.mu.Unlock()
		}
		err := cmd.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		run.ended = true
		if !closed { // it ended without saying how (no lock, no password)
			text := strings.TrimSpace(complaint.String())
			if text == "" {
				text = fmt.Sprint("wheelhouse ended: ", err)
			}
			end, _ := json.Marshal(map[string]any{"event": "error", "message": text, "written": false})
			s.record(end)
		}
	}()
	w.WriteHeader(http.StatusNoContent)
}

// record keeps an event for pages opened later, and tells the open ones.
// Of a progress bar only the last state is kept. Called with mu held.
func (s *Server) record(m []byte) {
	progress := []byte(`{"event":"progress"`)
	if n := len(s.history); n > 0 && hasPrefix(m, progress) && hasPrefix(s.history[n-1], progress) {
		s.history[n-1] = m
	} else {
		s.history = append(s.history, m)
	}
	s.tell(m)
}

func hasPrefix(b, p []byte) bool { return len(b) >= len(p) && string(b[:len(p)]) == string(p) }

// toFlow writes a line to the running flow.
func (s *Server) toFlow(w http.ResponseWriter, line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flow == nil || s.flow.ended {
		http.Error(w, "nothing is running", http.StatusConflict)
		return
	}
	if _, err := io.WriteString(s.flow.stdin, line+"\n"); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	var a struct {
		Erase      bool   `json:"erase"`
		Filesystem string `json:"filesystem"`
	}
	if !body(w, r, &a) {
		return
	}
	if !a.Erase {
		s.toFlow(w, "keep-data")
		return
	}
	if a.Filesystem != "" && a.Filesystem != "fat32" && a.Filesystem != "hfsplus" {
		http.Error(w, "no such filesystem", http.StatusBadRequest)
		return
	}
	s.toFlow(w, strings.TrimSpace("erase-data "+a.Filesystem))
}

// Finish asks a running flow to stop, where it can, and waits for its end:
// the server must not leave while the iPod is being written.
func (s *Server) Finish(waiting func()) {
	s.mu.Lock()
	run := s.flow
	busy := run != nil && !run.ended
	if busy {
		_, _ = io.WriteString(run.stdin, "abort\n")
	}
	s.mu.Unlock()
	if busy {
		waiting()
		<-run.done
	}
}

// --- the iPod's screen ---------------------------------------------------------

// screen is the one session with the iPod's screen, shared by the pages that
// show it; it ends with the last of them.
type screen struct {
	lines chan string
	stop  chan struct{}
	subs  map[chan []byte]bool
	last  [2][]byte // the last state and picture
}

func (s *Server) watchScreen(w http.ResponseWriter, r *http.Request) {
	ch := make(chan []byte, 8)
	s.mu.Lock()
	if s.flow != nil && !s.flow.ended {
		s.mu.Unlock()
		http.Error(w, "WheelHouse is working on the iPod.", http.StatusConflict)
		return
	}
	sc := s.screen
	if sc == nil {
		sc = &screen{lines: make(chan string, 256), stop: make(chan struct{}), subs: map[chan []byte]bool{}}
		s.screen = sc
		go s.host.Screen(sc.lines, sc.stop, func(png []byte) {
			s.show(sc, 1, map[string]any{"event": "frame", "png": base64.StdEncoding.EncodeToString(png)})
		}, func(screen, caption string) {
			s.show(sc, 0, map[string]any{"event": "state", "screen": screen, "caption": caption})
		})
	}
	sc.subs[ch] = true
	var first [][]byte
	for _, m := range sc.last {
		if m != nil {
			first = append(first, m)
		}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(sc.subs, ch)
		if len(sc.subs) == 0 {
			close(sc.stop)
			s.screen = nil
		}
	}()
	stream(w, r, first, ch)
}

// show sends a picture or a state to the pages; a page that is behind misses
// pictures, the next one has everything.
func (s *Server) show(sc *screen, which int, v any) {
	m, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sc.last[which] = m
	if which == 0 {
		sc.last[1] = nil
	}
	for ch := range sc.subs {
		select {
		case ch <- m:
		default:
		}
	}
}

func (s *Server) input(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Lines []string `json:"lines"`
	}
	if !body(w, r, &in) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.screen == nil {
		http.Error(w, "no iPod Screen is open", http.StatusConflict)
		return
	}
	for _, l := range in.Lines {
		select {
		case s.screen.lines <- l:
		default: // the iPod is behind
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
