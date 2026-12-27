package mcpsrv

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type broken struct{ h http.Header }

func (b broken) Header() http.Header       { return b.h }
func (b broken) WriteHeader(int)           {}
func (b broken) Write([]byte) (int, error) { return 0, errors.New("connection lost") }

func post(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	return r
}

func TestHiddenHandler(t *testing.T) {
	var buf bytes.Buffer
	h := Handler(NewServer(), slog.New(slog.NewTextHandler(&buf, nil)))

	h.ServeHTTP(broken{http.Header{}}, post("{not json"))
	if !strings.Contains(buf.String(), "connection lost") {
		t.Fatalf("transport error not logged: %q", buf.String())
	}

	ts := httptest.NewServer(h)
	defer ts.Close()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"now","arguments":{}}}`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(out), `"text"`) {
		t.Fatalf("call without session: %d %s", resp.StatusCode, out)
	}
}
