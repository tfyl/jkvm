package session

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// layoutsGetter is the shape the command layer detects with a type assertion;
// it lives in cmd, so this guards the signature from this side.
type layoutsGetter interface {
	KeyboardLayoutsJSON(ctx context.Context) ([]byte, bool, error)
}

var _ layoutsGetter = (*Session)(nil)

const sampleLayouts = `{"da-DK":{"a":{"key":"KeyA"},"A":{"key":"KeyA","shift":true}},"en-US":{"@":{"key":"Digit2","shift":true}}}`

// fetch runs KeyboardLayoutsJSON against a Session that was never dialled.
func fetch(t *testing.T, base string) (data []byte, ok bool, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return newSession(Options{BaseURL: base}).KeyboardLayoutsJSON(ctx)
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func setLayoutsTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := layoutsTimeout
	layoutsTimeout = d
	t.Cleanup(func() { layoutsTimeout = old })
}

func setLayoutsClient(t *testing.T, c *http.Client) {
	t.Helper()
	old := layoutsClient
	layoutsClient = c
	t.Cleanup(func() { layoutsClient = old })
}

func TestKeyboardLayoutsJSONOK(t *testing.T) {
	var gotMethod, gotPath, gotCookie string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotCookie = r.Method, r.URL.Path, r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleLayouts))
	})
	data, ok, err := fetch(t, srv.URL)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if string(data) != sampleLayouts {
		t.Errorf("data = %q, want the raw body", data)
	}
	if gotMethod != http.MethodGet || gotPath != "/static/keyboard-layouts.json" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotCookie != "" {
		t.Errorf("sent a cookie (%q) to an unauthenticated endpoint", gotCookie)
	}
}

func TestKeyboardLayoutsJSONTrailingSlashInBaseURL(t *testing.T) {
	var gotPath string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(sampleLayouts))
	})
	if _, ok, err := fetch(t, srv.URL+"/"); err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if gotPath != "/static/keyboard-layouts.json" {
		t.Errorf("path = %q", gotPath)
	}
}

// Firmware 0.5.9/0.5.10 answer a missing /static/ file with statigz's
// http.NotFound: 404, text/plain, "404 page not found".
func TestKeyboardLayoutsJSONMissingFile404(t *testing.T) {
	srv := serve(t, http.NotFound)
	data, ok, err := fetch(t, srv.URL)
	if err != nil || ok || data != nil {
		t.Fatalf("data=%q ok=%v err=%v, want nil,false,nil", data, ok, err)
	}
}

func TestKeyboardLayoutsJSONNotAJSONObject(t *testing.T) {
	tests := []struct{ name, body string }{
		{"html", "<!doctype html><html><head><title>JetKVM</title></head><body></body></html>"},
		{"empty", ""},
		{"whitespace", " \n\t"},
		{"array", `[{"key":"KeyA"}]`},
		{"string", `"da-DK"`},
		{"number", `42`},
		{"null", `null`},
		{"truncated object", `{"da-DK":{"a":{"key":"KeyA"}`},
		{"object then junk", `{"da-DK":{}} <html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			})
			data, ok, err := fetch(t, srv.URL)
			if err != nil || ok || data != nil {
				t.Fatalf("data=%q ok=%v err=%v, want nil,false,nil", data, ok, err)
			}
		})
	}
}

func TestKeyboardLayoutsJSONAcceptsSurroundingWhitespace(t *testing.T) {
	body := "\n  " + sampleLayouts + "\n"
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
	data, ok, err := fetch(t, srv.URL)
	if err != nil || !ok || string(data) != body {
		t.Fatalf("data=%q ok=%v err=%v", data, ok, err)
	}
}

func TestKeyboardLayoutsJSONOtherStatusesAreErrors(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "device is busy", code)
			})
			data, ok, err := fetch(t, srv.URL)
			if err == nil || ok || data != nil {
				t.Fatalf("data=%q ok=%v err=%v, want an error", data, ok, err)
			}
			for _, want := range []string{strconv.Itoa(code), "device is busy", "/static/keyboard-layouts.json"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, missing %q", err, want)
				}
			}
		})
	}
}

// padded returns a valid JSON object exactly n bytes long.
func padded(n int) []byte {
	const head, tail = `{"pad":"`, `"}`
	return []byte(head + strings.Repeat("x", n-len(head)-len(tail)) + tail)
}

func TestKeyboardLayoutsJSONBodyCap(t *testing.T) {
	t.Run("at the cap", func(t *testing.T) {
		body := padded(maxLayoutsBytes)
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
		data, ok, err := fetch(t, srv.URL)
		if err != nil || !ok || !bytes.Equal(data, body) {
			t.Fatalf("ok=%v err=%v len=%d", ok, err, len(data))
		}
	})
	t.Run("one byte over", func(t *testing.T) {
		body := padded(maxLayoutsBytes + 1)
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) })
		data, ok, err := fetch(t, srv.URL)
		if err == nil || ok || data != nil {
			t.Fatalf("data len=%d ok=%v err=%v, want an error", len(data), ok, err)
		}
		if !strings.Contains(err.Error(), "larger than 2 MiB") {
			t.Errorf("err = %q", err)
		}
	})
	t.Run("gzip expands past the cap", func(t *testing.T) {
		var zipped bytes.Buffer
		zw := gzip.NewWriter(&zipped)
		_, _ = zw.Write(padded(3 * maxLayoutsBytes))
		_ = zw.Close()
		if zipped.Len() > maxLayoutsBytes {
			t.Fatalf("test body didn't compress: %d bytes", zipped.Len())
		}
		srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				t.Errorf("Accept-Encoding = %q", r.Header.Get("Accept-Encoding"))
			}
			w.Header().Set("Content-Encoding", "gzip")
			_, _ = w.Write(zipped.Bytes())
		})
		data, ok, err := fetch(t, srv.URL)
		if err == nil || ok || data != nil {
			t.Fatalf("data len=%d ok=%v err=%v, want an error", len(data), ok, err)
		}
	})
}

func TestKeyboardLayoutsJSONGzipUnderTheCap(t *testing.T) {
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write([]byte(sampleLayouts))
	_ = zw.Close()
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(zipped.Bytes())
	})
	data, ok, err := fetch(t, srv.URL)
	if err != nil || !ok || string(data) != sampleLayouts {
		t.Fatalf("data=%q ok=%v err=%v", data, ok, err)
	}
}

func TestKeyboardLayoutsJSONTimeout(t *testing.T) {
	setLayoutsTimeout(t, 50*time.Millisecond)

	t.Run("no response", func(t *testing.T) {
		srv := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
		start := time.Now()
		data, ok, err := fetch(t, srv.URL)
		if err == nil || ok || data != nil {
			t.Fatalf("data=%q ok=%v err=%v, want an error", data, ok, err)
		}
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out after 50ms") {
			t.Errorf("err = %v", err)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("took %s", d)
		}
	})

	t.Run("stalls mid-body", func(t *testing.T) {
		srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
			// Promise more than we send, flush the start, then hang.
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte(`{"da-DK":`))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		data, ok, err := fetch(t, srv.URL)
		if err == nil || ok || data != nil {
			t.Fatalf("data=%q ok=%v err=%v, want an error", data, ok, err)
		}
		if !strings.Contains(err.Error(), "timed out after 50ms") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestKeyboardLayoutsJSONCancelledContext(t *testing.T) {
	var hits atomic.Int32
	srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(sampleLayouts))
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, ok, err := newSession(Options{BaseURL: srv.URL}).KeyboardLayoutsJSON(ctx)
	if err == nil || ok || data != nil {
		t.Fatalf("data=%q ok=%v err=%v, want an error", data, ok, err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "timed out") {
		t.Errorf("a caller cancel is reported as our timeout: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("server saw %d requests from a cancelled context", n)
	}
}

func TestKeyboardLayoutsJSONCancelWhileWaiting(t *testing.T) {
	srv := serve(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, ok, err := newSession(Options{BaseURL: srv.URL}).KeyboardLayoutsJSON(ctx)
	if err == nil || ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("ok=%v err=%v, want context.Canceled", ok, err)
	}
}

func TestKeyboardLayoutsJSONUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close() // nothing listens here any more

	data, ok, err := fetch(t, base)
	if err == nil || ok || data != nil {
		t.Fatalf("data=%q ok=%v err=%v, want an error", data, ok, err)
	}
	if !strings.Contains(err.Error(), "fetch keyboard layouts") {
		t.Errorf("err = %q, want it to say what failed", err)
	}
}

func TestKeyboardLayoutsJSONHTTPS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			t.Error("request wasn't over TLS")
		}
		_, _ = w.Write([]byte(sampleLayouts))
	}))
	t.Cleanup(srv.Close)

	t.Run("trusted certificate", func(t *testing.T) {
		setLayoutsClient(t, srv.Client())
		data, ok, err := fetch(t, srv.URL)
		if err != nil || !ok || string(data) != sampleLayouts {
			t.Fatalf("data=%q ok=%v err=%v", data, ok, err)
		}
	})

	// With the default client's settings the self-signed certificate is
	// rejected: this path verifies certificates like the rest of jkvm does.
	t.Run("default client verifies certificates", func(t *testing.T) {
		data, ok, err := fetch(t, srv.URL)
		if err == nil || ok || data != nil {
			t.Fatalf("data=%q ok=%v err=%v, want a certificate error", data, ok, err)
		}
		if !strings.Contains(err.Error(), "certificate") {
			t.Errorf("err = %q", err)
		}
	})
}
