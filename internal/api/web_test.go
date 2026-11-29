package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWebScreens(t *testing.T) {
	s := &Server{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Web: fstest.MapFS{
		"index.html":      {Data: []byte("<html>portal</html>")},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"logo.png":        {Data: []byte("png")},
	}}
	h := s.Handler()
	get := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}
	for _, c := range []struct {
		method, path string
		code         int
		body, cache  string
	}{
		{"GET", "/", 200, "portal", "no-cache"},
		{"GET", "/deploy", 200, "portal", "no-cache"}, // a screen route gets index.html
		{"GET", "/services/gpu-vm~aws-2", 200, "portal", "no-cache"},
		{"GET", "/assets/app-1.js", 200, "console.log", "immutable"},
		{"GET", "/logo.png", 200, "png", ""},
		{"GET", "/missing.js", 404, "", ""},       // a missing file is not a screen
		{"GET", "/../../etc/passwd", 307, "", ""}, // the mux cleans the path first
		{"POST", "/deploy", 405, "", ""},
	} {
		rec := get(c.method, c.path)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) || !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s %s = %d %q cache=%q", c.method, c.path, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	rec := httptest.NewRecorder()
	(&Server{Log: s.Log}).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/deploy", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("without Web the BFF serves no screens, got %d", rec.Code)
	}
}
