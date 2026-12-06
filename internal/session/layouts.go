package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// layoutsPath is where the firmware's UI build writes its keyboard layout
	// tables. The device serves /static/* without authentication.
	layoutsPath = "/static/keyboard-layouts.json"

	// maxLayoutsBytes caps the body we read. The real file is a few hundred
	// KiB; the cap only guards against a wrong or hostile server.
	maxLayoutsBytes = 2 << 20
)

var (
	// layoutsTimeout bounds the whole request, body included. It is a var so
	// tests don't wait seconds.
	layoutsTimeout = 5 * time.Second

	// layoutsClient is the client for the request. It is the same
	// http.DefaultClient that login and the media upload use, so any TLS
	// setup applied to the default transport applies here too. Tests swap it
	// to trust an httptest TLS server.
	layoutsClient = http.DefaultClient
)

// KeyboardLayoutsJSON returns the firmware's /static/keyboard-layouts.json.
//
// ok=false, err=nil: the firmware doesn't serve it (404, or the body isn't a
// JSON object). err != nil: the request failed. data is the raw body,
// unparsed.
//
// It is a plain HTTP GET: it never touches the WebRTC session or the signaling
// websocket, so it works whether or not the session is up, and it doesn't send
// the login cookie because /static needs none.
func (s *Session) KeyboardLayoutsJSON(ctx context.Context) (data []byte, ok bool, err error) {
	target := strings.TrimSuffix(s.opt.BaseURL, "/") + layoutsPath

	reqCtx, cancel := context.WithTimeout(ctx, layoutsTimeout)
	defer cancel()
	// fail adds the timeout to the message when our deadline expired but the
	// caller's context is still live, so the user sees "timed out after 5s"
	// rather than a bare "context deadline exceeded".
	fail := func(err error) error {
		if ctx.Err() == nil && errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("fetch keyboard layouts: timed out after %s: %w", layoutsTimeout, err)
		}
		return fmt.Errorf("fetch keyboard layouts: %w", err)
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil, false, fail(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := layoutsClient.Do(req)
	if err != nil {
		return nil, false, fail(err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotFound:
		// Firmware without the file: the static server answers a missing
		// path with a plain 404 (no SPA fallback under /static/).
		return nil, false, nil
	case http.StatusOK:
	default:
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return nil, false, fmt.Errorf("fetch keyboard layouts: GET %s: %s: %s", target, resp.Status, bytes.TrimSpace(snippet))
	}

	// The limit applies to the decoded stream (the transport un-gzips for
	// us), so a small compressed body can't expand past it.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLayoutsBytes+1))
	if err != nil {
		return nil, false, fail(err)
	}
	if len(body) > maxLayoutsBytes {
		return nil, false, fmt.Errorf("fetch keyboard layouts: GET %s: response larger than %d MiB", target, maxLayoutsBytes>>20)
	}
	if !isJSONObject(body) {
		// e.g. the UI's index.html served in place of the missing file.
		return nil, false, nil
	}
	return body, true, nil
}

// isJSONObject reports whether b is one complete JSON document whose top
// level is an object.
func isJSONObject(b []byte) bool {
	t := bytes.TrimSpace(b)
	return len(t) > 0 && t[0] == '{' && json.Valid(t)
}
