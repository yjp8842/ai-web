package api_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ai-web/internal/api"
	"ai-web/internal/fixtures"
	"ai-web/internal/mock"
	"ai-web/internal/mockexec"
	"ai-web/internal/portal"
)

type env struct {
	Data  json.RawMessage `json:"data"`
	Meta  map[string]any  `json:"meta"`
	Error *api.APIError   `json:"error"`
}

func server(t *testing.T) *httptest.Server {
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	p := portal.New(w.TB(), w.AI(), "gpu-vm", portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5},
		&mockexec.Executor{W: w, Speed: 0.001}, "mock")
	s := httptest.NewServer((&api.Server{P: p, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler())
	t.Cleanup(s.Close)
	return s
}

func call(t *testing.T, s *httptest.Server, method, path, body string) (int, env) {
	t.Helper()
	req, _ := http.NewRequest(method, s.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e env
	if err := json.NewDecoder(resp.Body).Decode(&e); err != nil {
		t.Fatalf("%s %s: not an envelope: %v", method, path, err)
	}
	if e.Meta["traceId"] == "" || resp.Header.Get("X-Trace-Id") == "" {
		t.Errorf("%s %s: missing traceId", method, path)
	}
	return resp.StatusCode, e
}

func TestReadEndpoints(t *testing.T) {
	s := server(t)
	for _, path := range []string{"/api/v1/status", "/api/v1/connections?provider=aws", "/api/v1/catalog/specs",
		"/api/v1/catalog/runtimes", "/api/v1/catalog/models?verified=true", "/api/v1/catalog/apps",
		"/api/v1/services", "/api/v1/services/gpu-vm~aws-2", "/api/v1/services/gpu-vm~aws-2/endpoints",
		"/api/v1/services/gpu-vm~gcp-us-central1-2/logs?tail=5", "/api/v1/instances", "/api/v1/tasks"} {
		code, e := call(t, s, http.MethodGet, path, "")
		if code != 200 || e.Error != nil {
			t.Errorf("GET %s: %d %+v", path, code, e.Error)
		}
	}
}

func TestErrors(t *testing.T) {
	s := server(t)
	cases := []struct {
		method, path, body string
		code               int
		errCode            string
	}{
		{"GET", "/api/v1/services/nope", "", 404, "NOT_FOUND"},
		{"GET", "/api/v1/catalog/models?limit=0", "", 400, "VALIDATION"},
		{"POST", "/api/v1/services", "{bad", 400, "VALIDATION"},
		{"POST", "/api/v1/services", `{"name":"x"}`, 400, "VALIDATION"},
		{"POST", "/api/v1/services", `{"name":"aws-2","specId":"aws+us-east-1+g6.2xlarge","modelId":"qwen3-vl-8b","artifactId":"ollama-gguf"}`, 409, "CONFLICT"},
		{"POST", "/api/v1/services/gpu-vm~aws-2/layers/app/start", "", 409, "CONFLICT"},
		{"POST", "/api/v1/services/gpu-vm~aws-2/layers/disk/start", "", 400, "VALIDATION"},
		{"GET", "/api/v1/nope", "", 404, "NOT_FOUND"},
		{"DELETE", "/api/v1/services/gpu-vm~aws-2", "", 403, "FORBIDDEN"}, // ETRI's VM, not the portal's
		{"DELETE", "/api/v1/services/gpu-vm~nope", "", 404, "NOT_FOUND"},
	}
	for _, c := range cases {
		code, e := call(t, s, c.method, c.path, c.body)
		if code != c.code || e.Error == nil || e.Error.Code != c.errCode {
			t.Errorf("%s %s: got %d %+v, want %d %s", c.method, c.path, code, e.Error, c.code, c.errCode)
		}
	}
}

func TestNoSecretsInResponses(t *testing.T) {
	s := server(t)
	for _, path := range []string{"/api/v1/services", "/api/v1/services/gpu-vm~gcp-us-central1-2/logs", "/api/v1/status"} {
		resp, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body := string(b)
		for _, bad := range []string{"VLLM_API_KEY\":\"", "\"compose\":", "\"env\":"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s leaks %q", path, bad)
			}
		}
	}
}

func TestAPIKeyShownOnlyOnRequest(t *testing.T) {
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	const key = "abcdef0123456789abcdef0123456789"
	eps, _ := w.AI().Endpoints(t.Context(), "gpu-vm")
	for _, e := range eps {
		if e.NodeID == "gcp-us-central1-2" && e.Type == "inference" {
			e.APIKey = key
			w.UpsertEndpoint(e)
		}
	}
	p := portal.New(w.TB(), w.AI(), "gpu-vm", portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}, nil, "mock")
	s := httptest.NewServer((&api.Server{P: p, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler())
	defer s.Close()

	resp, err := http.Get(s.URL + "/api/v1/services/gpu-vm~gcp-us-central1-2/endpoints")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if body := string(b); strings.Contains(body, key) || !strings.Contains(body, "****6789") ||
		!strings.Contains(body, `"modelName":"mistralai/Ministral-3-8B-Instruct-2512"`) {
		t.Errorf("endpoints: the key must stay masked and the model name must be there: %s", body)
	}

	req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/v1/services/gpu-vm~gcp-us-central1-2/api-key", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Data struct {
			APIKey string `json:"apiKey"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if resp.StatusCode != 200 || got.Data.APIKey != key || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("api-key: %d %q cache=%q", resp.StatusCode, got.Data.APIKey, resp.Header.Get("Cache-Control"))
	}
	if code, e := call(t, s, http.MethodPost, "/api/v1/services/gpu-vm~azure-1/api-key", ""); code != 404 || e.Error == nil {
		t.Errorf("Ollama has no key: %d %+v", code, e.Error)
	}
	if code, _ := call(t, s, http.MethodGet, "/api/v1/services/gpu-vm~gcp-us-central1-2/api-key", ""); code == 200 {
		t.Error("the key is only given by POST")
	}
}
