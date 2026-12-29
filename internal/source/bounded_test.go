package source

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func quickly(t *testing.T) {
	t.Helper()
	header, stall := headerTimeout, stallTimeout
	headerTimeout, stallTimeout = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { headerTimeout, stallTimeout = header, stall })
}

func server(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func TestAServerThatSendsNoHeadersIsGivenUp(t *testing.T) {
	quickly(t)
	srv := server(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if _, err := Do(t.Context(), srv.Client(), http.MethodGet, srv.URL, false); !errors.Is(err, errNoAnswer) {
		t.Fatal(err)
	}
}

func TestABodyThatStopsIsGivenUpButASlowOneIsNot(t *testing.T) {
	quickly(t)
	for stops := range map[bool]int{true: 0, false: 0} {
		srv := server(t, func(w http.ResponseWriter, r *http.Request) {
			for range 8 {
				_, _ = w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(30 * time.Millisecond)
				if stops {
					<-r.Context().Done()
					return
				}
			}
		})
		res, err := Do(t.Context(), srv.Client(), http.MethodGet, srv.URL, false)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if stops != errors.Is(err, errStalled) || (!stops && len(body) != 8) {
			t.Fatalf("stops %v: read %d bytes, %v", stops, len(body), err)
		}
	}
}

func TestAnErrorStatusNeverRepeatsTheServersWords(t *testing.T) {
	srv := server(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, buffered, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = buffered.WriteString("HTTP/1.1 500 \x1b]0;owned\x07\r\nContent-Length: 0\r\n\r\n")
		_ = buffered.Flush()
	})
	_, err := Do(t.Context(), srv.Client(), http.MethodGet, srv.URL, false)
	if err == nil || strings.Contains(err.Error(), "owned") || !strings.HasSuffix(err.Error(), "500 Internal Server Error") {
		t.Fatalf("%q", err)
	}
}
