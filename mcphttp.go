package main

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// The same MCP tools over HTTP, at /mcp under the base path, so an agent needs
// only an address and a token and nothing installed. It is the "streamable
// HTTP" transport at its simplest: each POST carries one message and gets its
// answer as JSON. There are no sessions and no streams, which the protocol
// allows, because the server never has anything to say unasked.

const maxMCPBody = 1 << 20

// mcpHandler answers MCP messages. A tool runs by sending its API requests
// through api, the server's own routes, with the caller's token; so it meets
// exactly the checks any other client does.
func mcpHandler(p string, api http.Handler) http.HandlerFunc {
	inside := &http.Client{Transport: handlerTransport{api}}
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := bearerToken(r)
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMCPBody))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "The message is too large")
			return
		}
		c := &mcpClient{base: "http://trbillo.internal" + p, token: token, http: inside}
		reply := c.answer(bytes.TrimSpace(body))
		w.Header().Set("Cache-Control", "no-store")
		if reply == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, http.StatusOK, reply)
	}
}

// requireToken lets in only requests that carry a token. Without this a
// signed-in browser's cookie would do, and another site could use it.
func requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := bearerToken(r); !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "Send an API token: Authorization: Bearer trb_...")
			return
		}
		next.ServeHTTP(w, r)
	}
}

// handlerTransport hands requests to a handler in this process.
type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	in := r.Clone(r.Context())
	if in.Body == nil {
		in.Body = http.NoBody
	}
	in.Host = r.URL.Host
	in.URL = &url.URL{Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: r.URL.RawQuery}
	in.RequestURI = in.URL.RequestURI()
	in.RemoteAddr = "127.0.0.1:0"
	out := &memoryResponse{header: http.Header{}}
	t.h.ServeHTTP(out, in)
	if out.status == 0 {
		out.status = http.StatusOK
	}
	return &http.Response{
		StatusCode: out.status, Status: strconv.Itoa(out.status) + " " + http.StatusText(out.status),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: out.header, Body: io.NopCloser(&out.body), ContentLength: int64(out.body.Len()), Request: r,
	}, nil
}

type memoryResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (m *memoryResponse) Header() http.Header { return m.header }
func (m *memoryResponse) WriteHeader(status int) {
	if m.status == 0 {
		m.status = status
	}
}
func (m *memoryResponse) Write(b []byte) (int, error) {
	m.WriteHeader(http.StatusOK)
	return m.body.Write(b)
}
