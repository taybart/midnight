package pages

import (
	"bytes"
	"maps"
	"net/http"
	"sync"
	"time"

	lua "github.com/taybart/midnight"
)

// Pages with <Loading> can be sent in parts: the page with its fallbacks, then
// what's in each <Loading> as it's rendered, all in one response. That's only
// if it takes longer than StreamDelay, otherwise the page is sent whole, and
// errors are still a 500.
//
// Lua blocks while it renders (ex. waiting for a request), so the first part is
// rendered up front, and a timer sends it.

const (
	// StreamDelay is how long to wait for the whole page before sending it with
	// fallbacks.
	StreamDelay = 50 * time.Millisecond
	// partTimeout is how long the client has to receive each part. (A server's
	// WriteTimeout is for the whole response, which includes waiting for what's
	// slow.)
	partTimeout = 15 * time.Second
)

// CanStream is whether a page can be sent in parts for this request: only when
// a browser is loading it. What fetches pages in other ways (crawlers, curl,
// js) doesn't run the scripts that put the parts in place, so it gets the whole
// page. (Browsers only send the header to https and localhost.)
func CanStream(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate"
}

// Parts sends an html page in parts: Start, Send any number of times, End.
type Parts struct {
	w    http.ResponseWriter
	tail []byte
}

// NewParts returns a Parts that writes to w.
func NewParts(w http.ResponseWriter) *Parts { return &Parts{w: w} }

// Start sends the headers and the page, up to its </body>.
func (p *Parts) Start(res Response) {
	end := bytes.LastIndex(res.Body, []byte("</body>"))
	if end < 0 {
		end = len(res.Body)
	}
	p.tail = res.Body[end:]
	res.Body = res.Body[:end]
	h := p.w.Header()
	for k, v := range res.Headers {
		h.Set(k, v)
	}
	for _, c := range res.Cookies {
		http.SetCookie(p.w, c)
	}
	h.Del("Content-Length")
	h.Set("X-Accel-Buffering", "no") // (nginx would wait for all of it)
	p.deadline()
	p.w.WriteHeader(res.Status)
	p.write(res.Body)
}

// Send adds html to the page.
func (p *Parts) Send(html []byte) {
	if len(html) > 0 {
		p.deadline()
		p.write(html)
	}
}

// End sends the rest of the page.
func (p *Parts) End() { p.Send(p.tail) }

func (p *Parts) deadline() {
	_ = http.NewResponseController(p.w).SetWriteDeadline(time.Now().Add(partTimeout))
}

// (errors mean the visitor left: the page is still finished, for a cache)
func (p *Parts) write(b []byte) {
	_, _ = p.w.Write(b)
	_ = http.NewResponseController(p.w).Flush()
}

// StreamOptions are the options of Stream.
type StreamOptions struct {
	// Edit changes the page before it's sent with its fallbacks (ex. to add a
	// script). Response doesn't have the change, it's for the caller to do.
	Edit func(Response) Response
	// OnError is called with the errors that aren't returned: the ones an
	// <Errored> handled, and the ones after part of the page was sent.
	OnError func(error)
}

// Streamed is a page rendered by Stream.
type Streamed struct {
	// Response is the whole page, the same as if it wasn't streamed.
	Response
	// Sent is whether the page was sent. If not, it's for the caller to send.
	Sent bool
	// Interactive is whether the page has actions. If it was also sent, they
	// were only found after that, which doesn't work: the page reloads, and the
	// caller shouldn't stream it again.
	Interactive bool
	// Failed is whether part of the page failed, so it shouldn't be cached.
	Failed bool
}

// Stream renders a mounted page (see Mount), and sends it to w in parts if
// that takes a while. A page that isn't a markup element (ex. a response table) is
// only rendered. Use it if CanStream.
func Stream(l *lua.LState, page lua.LValue, w http.ResponseWriter, opts StreamOptions) (Streamed, error) {
	markup, isElement, err := MarkupElement(l, page)
	if err != nil {
		return Streamed{}, err
	}
	if !isElement {
		res, err := MapResult(l, page)
		if err != nil {
			return Streamed{}, err
		}
		interactive, err := IsInteractive(l)
		return finishStream(l, Streamed{Response: res, Interactive: interactive}, opts), err
	}
	if err := l.CallByParam(lua.P{Fn: l.GetField(markup, "stream"), NRet: 1, Protect: true}, page); err != nil {
		return Streamed{}, err
	}
	stream := l.Get(-1)
	l.Pop(1)
	call := func(method string) (lua.LValue, error) {
		if err := l.CallByParam(lua.P{Fn: l.GetField(stream, method), NRet: 1, Protect: true}, stream); err != nil {
			return nil, err
		}
		v := l.Get(-1)
		l.Pop(1)
		return v, nil
	}
	interactive := func() bool {
		if err == nil {
			var is bool
			is, err = IsInteractive(l)
			return is
		}
		return false
	}
	pending := func() bool {
		if err != nil {
			return false
		}
		var v lua.LValue
		v, err = call("has_pending")
		return err == nil && lua.LVAsBool(v)
	}

	out := Streamed{}
	parts := NewParts(w)
	// mu is for sent, done, and parts, which the timer uses too
	var mu sync.Mutex
	var sent, done bool
	if pending() && !interactive() {
		shell, err := call("shell")
		if err != nil {
			return Streamed{}, err
		}
		first := htmlResponse(lua.LVAsString(shell))
		if opts.Edit != nil {
			first.Headers = maps.Clone(first.Headers)
			first = opts.Edit(first)
		}
		// (whether the rest works isn't known yet)
		first.Headers["Cache-Control"] = "no-cache"
		timer := time.AfterFunc(StreamDelay, func() {
			mu.Lock()
			defer mu.Unlock()
			if !done {
				sent = true
				parts.Start(first)
			}
		})
		defer timer.Stop()
	}
	// stop keeps the timer from sending the page, if it hasn't yet
	stop := func() bool {
		mu.Lock()
		defer mu.Unlock()
		done = true
		return sent
	}
	defer stop()

	for pending() {
		_, stepErr := call("step")
		mu.Lock()
		wasSent := sent
		if stepErr != nil && !sent {
			done = true
		}
		mu.Unlock()
		if stepErr != nil {
			if !wasSent {
				return Streamed{}, stepErr
			}
			out.Failed = true
			if opts.OnError != nil {
				opts.OnError(stepErr)
			}
		}
		if wasSent {
			if interactive() {
				parts.Send([]byte("<script>location.reload()</script>"))
				break
			}
			if html, chunkErr := call("chunks"); chunkErr == nil {
				parts.Send([]byte(lua.LVAsString(html)))
			} else {
				err = chunkErr
			}
		}
	}
	out.Sent = stop()
	out.Interactive = interactive()
	if out.Sent && err == nil && !out.Interactive {
		// (what was rendered just before the timer)
		var html lua.LValue
		if html, err = call("chunks"); err == nil {
			parts.Send([]byte(lua.LVAsString(html)))
		}
	}
	if out.Sent {
		parts.End()
	}
	if err == nil && !(out.Sent && out.Interactive) {
		var html lua.LValue
		if html, err = call("document"); err == nil {
			out.Response = htmlResponse(lua.LVAsString(html))
		}
	}
	if err != nil {
		if !out.Sent {
			return Streamed{}, err
		}
		out.Failed = true
		if opts.OnError != nil {
			opts.OnError(err)
		}
	}
	return finishStream(l, out, opts), nil
}

func htmlResponse(html string) Response {
	return Response{
		Status:  http.StatusOK,
		Headers: map[string]string{"Content-Type": HTMLContentType},
		Body:    []byte(html),
	}
}

func finishStream(l *lua.LState, out Streamed, opts StreamOptions) Streamed {
	for _, err := range Errors(l) {
		out.Failed = true
		if opts.OnError != nil {
			opts.OnError(err)
		}
	}
	return out
}
