// Package network provides network utilities for the SuperXray web panel,
// including automatic HTTP to HTTPS redirection functionality.
package network

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// AutoHttpsConn wraps a net.Conn to provide automatic HTTP to HTTPS redirection.
// It intercepts the first read to detect HTTP requests and responds with a 307 redirect
// to the HTTPS equivalent URL. Subsequent reads work normally for HTTPS connections.
type AutoHttpsConn struct {
	net.Conn

	allowedDomain string
	firstBuf      []byte
	firstErr      error
	bufMu         sync.Mutex

	readRequestOnce sync.Once
}

// NewAutoHttpsConn creates a new AutoHttpsConn that wraps the given connection.
// It enables automatic redirection of HTTP requests to HTTPS.
func NewAutoHttpsConn(conn net.Conn) net.Conn {
	return NewAutoHttpsConnWithDomain(conn, "")
}

// NewAutoHttpsConnWithDomain creates an AutoHttpsConn that validates Host against allowedDomain when set.
func NewAutoHttpsConnWithDomain(conn net.Conn, allowedDomain string) net.Conn {
	return &AutoHttpsConn{
		Conn:          conn,
		allowedDomain: strings.TrimSpace(allowedDomain),
	}
}

func (c *AutoHttpsConn) readRequest() {
	// A TCP read can end anywhere in the request headers. Retain every byte
	// until a complete header parses, so TLS and unrecognised input can replay it.
	for {
		start := len(c.firstBuf)
		chunk := min(2048, http.DefaultMaxHeaderBytes-start)
		if chunk == 0 {
			return
		}
		c.firstBuf = slices.Grow(c.firstBuf, chunk)
		n, err := c.Conn.Read(c.firstBuf[start : start+chunk])
		c.firstBuf = c.firstBuf[:start+n]
		c.firstErr = err
		if n == 0 || c.firstBuf[0] < '!' || c.firstBuf[0] > '~' {
			return
		}
		// Include the last two bytes of the previous read for split delimiters.
		tail := c.firstBuf[max(0, start-2):]
		if bytes.Contains(tail, []byte("\n\r\n")) || bytes.Contains(tail, []byte("\n\n")) {
			break
		}
		if err != nil {
			return
		}
	}
	reader := bytes.NewReader(c.firstBuf)
	bufReader := bufio.NewReader(reader)
	request, err := http.ReadRequest(bufReader)
	if err != nil {
		return
	}
	resp := http.Response{
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     http.Header{},
	}
	host := strings.TrimSpace(request.Host)
	hostname, ok := parseValidRedirectHostname(host)
	if !ok {
		resp.StatusCode = http.StatusBadRequest
		_ = resp.Write(c.Conn)
		_ = c.Close()
		c.firstBuf = nil
		return
	}
	if c.allowedDomain != "" && !strings.EqualFold(hostname, c.allowedDomain) {
		resp.StatusCode = http.StatusForbidden
		_ = resp.Write(c.Conn)
		_ = c.Close()
		c.firstBuf = nil
		return
	}
	targetURI, ok := sanitizeRedirectTarget(request)
	if !ok {
		resp.StatusCode = http.StatusBadRequest
		_ = resp.Write(c.Conn)
		_ = c.Close()
		c.firstBuf = nil
		return
	}
	resp.StatusCode = http.StatusTemporaryRedirect
	location := fmt.Sprintf("https://%s%s", host, targetURI)
	resp.Header.Set("Location", location)
	if err := resp.Write(c.Conn); err != nil {
		return
	}
	if err := c.Close(); err != nil {
		return
	}
	c.firstBuf = nil
}

func parseValidRedirectHostname(host string) (string, bool) {
	if host == "" || strings.ContainsAny(host, " \t\r\n/@\\") {
		return "", false
	}
	if strings.HasPrefix(host, "[") {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		} else if !strings.HasSuffix(host, "]") {
			return "", false
		}
		trimmed := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		if net.ParseIP(trimmed) == nil {
			return "", false
		}
		return trimmed, true
	}
	if strings.Count(host, ":") == 1 {
		h, p, err := net.SplitHostPort(host)
		if err != nil || h == "" || p == "" {
			return "", false
		}
		host = h
	} else if strings.Contains(host, ":") {
		return "", false
	}
	return host, host != ""
}

func sanitizeRedirectTarget(request *http.Request) (string, bool) {
	if request == nil || request.URL == nil {
		return "", false
	}
	rawURI := request.RequestURI
	if !strings.HasPrefix(rawURI, "/") || strings.HasPrefix(rawURI, "//") || strings.ContainsAny(rawURI, "\r\n\\") {
		return "", false
	}
	path := request.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", false
	}
	if request.URL.RawQuery != "" {
		return path + "?" + request.URL.RawQuery, true
	}
	return path, true
}

// Read implements the net.Conn Read method with automatic HTTPS redirection.
// On the first read, it checks if the request is HTTP and redirects to HTTPS if so.
// Subsequent reads work normally.
func (c *AutoHttpsConn) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	c.readRequestOnce.Do(c.readRequest)
	c.bufMu.Lock()
	if len(c.firstBuf) > 0 {
		n := copy(buf, c.firstBuf)
		c.firstBuf = c.firstBuf[n:]
		c.bufMu.Unlock()
		return n, nil
	}
	c.firstBuf = nil
	err := c.firstErr
	c.firstErr = nil
	c.bufMu.Unlock()
	if err != nil {
		return 0, err
	}

	return c.Conn.Read(buf)
}
