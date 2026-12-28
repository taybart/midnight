package pages_test

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	lua "github.com/taybart/midnight"
	"github.com/taybart/midnight/pages"
)

// streamServer serves a page, which can use slow(name): it waits for open(name).
type streamServer struct {
	*httptest.Server
	mu    sync.Mutex
	gates map[string]chan struct{}
	errs  []string
}

func (s *streamServer) gate(name string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gates[name] == nil {
		s.gates[name] = make(chan struct{})
	}
	return s.gates[name]
}

func (s *streamServer) open(name string) { close(s.gate(name)) }

func (s *streamServer) errors() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.errs, "\n")
}

func newStreamServer(t *testing.T, src string, opts ...pages.Option) *streamServer {
	t.Helper()
	s := &streamServer{gates: map[string]chan struct{}{}}
	eng := pages.New(pages.Options{
		Setup: func(l *lua.LState, _ *http.Request) error {
			l.SetGlobal("slow", l.NewFunction(func(l *lua.LState) int {
				select {
				case <-s.gate(l.CheckString(1)):
				case <-time.After(5 * time.Second):
					l.RaiseError("never opened")
				}
				l.Push(l.Get(1))
				return 1
			}))
			return nil
		},
		OnError: func(_ *http.Request, err error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.errs = append(s.errs, err.Error())
		},
	})
	s.Server = httptest.NewServer(eng.Source(
		"local { Loading, Errored, css } = require('midnight.markup')\n"+src, opts...))
	t.Cleanup(func() { s.Close(); eng.Close() })
	return s
}

// load requests the page like a browser does.
func (s *streamServer) load(t *testing.T) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, _ := http.NewRequest("GET", s.URL, nil)
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res, bufio.NewReader(res.Body)
}

func readUntil(t *testing.T, r *bufio.Reader, want string) string {
	t.Helper()
	var b strings.Builder
	for !strings.Contains(b.String(), want) {
		c, err := r.ReadByte()
		if err != nil {
			t.Fatalf("no %q (%v) in\n%s", want, err, b.String())
		}
		b.WriteByte(c)
	}
	return b.String()
}

func rest(r io.Reader) string {
	b, _ := io.ReadAll(r)
	return string(b)
}

const slowPage = `
local A = () -> <p>{slow('a')}</p>
local B = () -> { slow('b'); local s = css({ late = { color = 'red' } }); return <p class={s.late}>b</p> }
return <html><head></head><body><h1>hi</h1>
<ul><Loading fallback={<i>wait a</i>}><A/></Loading></ul>
<Loading fallback={<i>wait b</i>}><B/></Loading>
</body></html>`

func TestStreamSlow(t *testing.T) {
	s := newStreamServer(t, slowPage, pages.Cache(time.Minute))
	res, r := s.load(t)
	first := readUntil(t, r, "<i>wait b</i><!--/mn:2-->")
	if !strings.Contains(first, "<h1>hi</h1>") || !strings.Contains(first, "<ul><!--mn:1--><i>wait a</i><!--/mn:1--></ul>") || strings.Contains(first, "<p>") {
		t.Fatalf("first part:\n%s", first)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control %q", cc)
	}
	s.open("a")
	a := readUntil(t, r, "</script>")
	if !strings.Contains(a, "<template><!--mn:1--><p>a</p><!--/mn:1--></template><script>") || strings.Contains(a, "</body>") {
		t.Fatalf("a:\n%s", a)
	}
	s.open("b")
	b := rest(r)
	if !strings.Contains(b, "color: red") || !strings.Contains(b, `">b</p>`) || !strings.HasSuffix(b, "</body></html>") {
		t.Fatalf("b:\n%s", b)
	}

	// the finished page is cached, and the same as one that isn't streamed
	cached, r := s.load(t)
	got := rest(r)
	if cached.Header.Get("Cache-Control") != "public, max-age=60" || strings.Contains(got, "wait") || strings.Contains(got, "mn:") {
		t.Fatalf("cached: %v\n%s", cached.Header, got)
	}
	plain := newStreamServer(t, slowPage)
	plain.open("a")
	plain.open("b")
	if _, want := get(t, plain.URL); got != want {
		t.Errorf("streamed:\n%s\nnot streamed:\n%s", got, want)
	}
}

// A page that's ready before StreamDelay is sent whole, and so is one for
// anything but a browser's page load.
func TestStreamWhole(t *testing.T) {
	s := newStreamServer(t, slowPage)
	go func() {
		time.Sleep(4 * pages.StreamDelay)
		s.open("a")
		s.open("b")
	}()
	_, waited := get(t, s.URL)
	res, r := s.load(t) // (now fast)
	if fast := rest(r); fast != waited || res.ContentLength < 0 || strings.Contains(fast, "mn:") || strings.Contains(fast, "wait") {
		t.Errorf("fast:\n%s\nnot a page load:\n%s", fast, waited)
	}
}

func TestStreamErrors(t *testing.T) {
	const page = `
local Bad = () -> { slow('bad'); error('secret') }
local Slow = () -> <p>{slow('other')}</p>
return <html><body>
<Errored fallback={(e) -> <b>sorry</b>}>
  <Loading fallback="wait 1"><Bad/></Loading>
  <Loading fallback="wait 2"><Slow/></Loading>
</Errored>
<Loading fallback="wait 3"><p>{() -> slow('last')}</p></Loading>
</body></html>`
	s := newStreamServer(t, page, pages.Cache(time.Minute))
	_, r := s.load(t)
	readUntil(t, r, "wait 3")
	s.open("bad")
	// replaces the whole <Errored>, and doesn't wait for the rest of it
	if got := readUntil(t, r, "</script>"); !strings.Contains(got, "<template><!--mn:1--><b>sorry</b><!--/mn:1--></template>") {
		t.Fatalf("got\n%s", got)
	}
	s.open("last")
	if got := rest(r); !strings.Contains(got, "<p>last</p>") || strings.Contains(got, "secret") {
		t.Fatalf("got\n%s", got)
	}
	if !strings.Contains(s.errors(), "secret") {
		t.Errorf("not logged: %q", s.errors())
	}
	if res, body := get(t, s.URL); res.Header.Get("Cache-Control") != "" || !strings.Contains(body, "sorry") {
		t.Errorf("a failed page was cached: %v\n%s", res.Header, body)
	}

	// without an <Errored>: a 500 if nothing was sent, or else it's left out
	const unhandled = `
return <html><body><Loading fallback="wait"><p>{() -> { slow('x'); error('oops') }}</p></Loading><hr/></body></html>`
	s = newStreamServer(t, unhandled)
	_, r = s.load(t)
	readUntil(t, r, "wait")
	s.open("x")
	if got := rest(r); !strings.Contains(got, "<template><!--mn:1--><!--/mn:1--></template>") || !strings.Contains(s.errors(), "oops") {
		t.Errorf("got\n%s\nlogged %q", got, s.errors())
	}
	if res, _ := s.load(t); res.StatusCode != 500 {
		t.Errorf("status %d", res.StatusCode)
	}
}

func TestStreamNested(t *testing.T) {
	s := newStreamServer(t, `
local Inner = () -> <b>{slow('inner')}</b>
local Outer = () -> <div>{slow('outer')}<Loading fallback="wait inner"><Inner/></Loading></div>
return <html><body><Loading fallback="wait outer"><Outer/></Loading></body></html>`)
	_, r := s.load(t)
	readUntil(t, r, "wait outer")
	s.open("outer")
	if got := readUntil(t, r, "</script>"); !strings.Contains(got, "<div>outer<!--mn:2-->wait inner<!--/mn:2--></div>") {
		t.Fatalf("got\n%s", got)
	}
	s.open("inner")
	if got := rest(r); !strings.Contains(got, "<template><!--mn:2--><b>inner</b><!--/mn:2--></template>") {
		t.Fatalf("got\n%s", got)
	}
}

// Pages with actions aren't streamed. One that's found to have some after it was
// sent reloads, once.
func TestStreamInteractive(t *testing.T) {
	s := newStreamServer(t, `
return <html><body><button onclick={() -> {}}>x</button>
<Loading fallback="hold on"><p>{() -> slow('x')}</p></Loading></body></html>`)
	time.AfterFunc(4*pages.StreamDelay, func() { s.open("x") })
	_, r := s.load(t)
	if got := rest(r); strings.Contains(got, "hold on") || !strings.Contains(got, "<p>x</p>") || !strings.Contains(got, "midnight.rpc") {
		t.Errorf("got\n%s", got)
	}

	s = newStreamServer(t, `
local Late = () -> { slow('y'); return <button onclick={() -> {}}>y</button> }
return <html><body><Loading fallback="hold on"><Late/></Loading></body></html>`)
	_, r = s.load(t)
	readUntil(t, r, "hold on")
	s.open("y")
	if got := rest(r); !strings.Contains(got, "location.reload()") {
		t.Errorf("got\n%s", got)
	}
	_, r = s.load(t)
	if got := rest(r); strings.Contains(got, "location.reload()</script></body>") || !strings.Contains(got, "midnight.rpc(") {
		t.Errorf("after the reload:\n%s", got)
	}
}
