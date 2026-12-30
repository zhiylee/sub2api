package usagetiming

import (
	"context"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"time"
)

// Only time model dispatches. The request context can also reach token
// refresh, file uploads, probes and other auxiliary HTTP calls.
func modelRequest(req *http.Request) bool {
	if req.Method != http.MethodPost || req.URL == nil {
		return false
	}
	path := strings.TrimRight(req.URL.Path, "/")
	for _, suffix := range []string{
		"/responses", "/responses/compact", "/messages", "/chat/completions",
		"/embeddings", "/images/generations", "/images/edits",
		":generateContent", ":streamGenerateContent", "/invoke", "/invoke-with-response-stream",
	} {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// TraceHTTP is called once per logical dispatch. A transport can repeat or
// omit hooks, so never pair timestamps across redirects or transparent retries.
func TraceHTTP(ctx context.Context, req *http.Request) (context.Context, *Attempt) {
	t := From(ctx)
	if t == nil || !modelRequest(req) {
		return ctx, nil
	}
	a := t.begin(time.Now(), false)
	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !a.get.IsZero() {
				a.invalid = true
			}
			a.get = time.Now()
		},
		GotConn: func(httptrace.GotConnInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if a.get.IsZero() || !a.got.IsZero() {
				a.invalid = true
			}
			a.got = time.Now()
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if info.Err != nil || a.got.IsZero() || !a.wrote.IsZero() || (t.last == a && !t.output.IsZero()) {
				a.invalid = true
				return
			}
			a.wrote = time.Now()
		},
	}
	return httptrace.WithClientTrace(ctx, trace), a
}

// Plugin dispatches bypass net/http. Count the attempt without inventing
// connection or write timestamps for work performed in the plugin process.
func PluginResponse(req *http.Request, start time.Time, resp *http.Response, err error) {
	t := From(req.Context())
	if t == nil || !modelRequest(req) {
		return
	}
	a := t.begin(start, false)
	if err != nil || resp == nil || resp.Body == nil {
		a.End()
		return
	}
	resp.Body = &pluginBody{ReadCloser: resp.Body, attempt: a}
}

type pluginBody struct {
	io.ReadCloser
	attempt *Attempt
}

func (b *pluginBody) Close() error {
	b.attempt.End()
	return b.ReadCloser.Close()
}
