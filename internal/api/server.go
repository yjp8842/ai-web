// Package api is the portal's HTTP API (/api/v1). Every response uses the
// TM-AI-MCMP-02 envelope {data, meta, error}.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ai-web/internal/aiapi"
	"ai-web/internal/aiapp"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

type Server struct {
	P   *portal.Portal
	Log *slog.Logger
	// Web, when set, holds the built screens (web/dist) served at every path
	// outside /api. Empty in development, where Vite serves them.
	Web fs.FS
}

type Meta struct {
	TraceID string `json:"traceId"`
	Mode    string `json:"mode,omitempty"`
	Total   *int   `json:"total,omitempty"`
	Limit   *int   `json:"limit,omitempty"`
	Offset  *int   `json:"offset,omitempty"`
}

type APIError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

type envelope struct {
	Data  any       `json:"data"`
	Meta  Meta      `json:"meta"`
	Error *APIError `json:"error"`
}

func newTraceID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/status", s.status)
	mux.HandleFunc("GET /api/v1/connections", s.connections)
	mux.HandleFunc("GET /api/v1/catalog/specs", s.specs)
	mux.HandleFunc("GET /api/v1/catalog/runtimes", s.runtimes)
	mux.HandleFunc("GET /api/v1/catalog/models", s.models)
	mux.HandleFunc("GET /api/v1/catalog/apps", s.apps)
	mux.HandleFunc("GET /api/v1/services", s.services)
	mux.HandleFunc("POST /api/v1/services", s.createService)
	mux.HandleFunc("GET /api/v1/services/{id}", s.service)
	mux.HandleFunc("GET /api/v1/services/{id}/endpoints", s.endpoints)
	mux.HandleFunc("POST /api/v1/services/{id}/api-key", s.apiKey)
	mux.HandleFunc("DELETE /api/v1/services/{id}", s.deleteService)
	mux.HandleFunc("GET /api/v1/services/{id}/logs", s.logs)
	mux.HandleFunc("POST /api/v1/services/{id}/layers/{layer}/{action}", s.layerAction)
	mux.HandleFunc("POST /api/v1/services/{id}/start-all", s.allAction("start"))
	mux.HandleFunc("POST /api/v1/services/{id}/stop-all", s.allAction("stop"))
	mux.HandleFunc("GET /api/v1/instances", s.instances)
	mux.HandleFunc("GET /api/v1/tasks", s.tasks)
	mux.HandleFunc("GET /api/v1/tasks/{id}", s.task)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		s.fail(w, r, http.StatusNotFound, "NOT_FOUND", "없는 경로입니다", nil)
	})
	if s.Web != nil {
		mux.Handle("/", webHandler(s.Web))
	}
	return s.middleware(mux)
}

type statusRecorder struct {
	http.ResponseWriter
	code int
}

func (r *statusRecorder) WriteHeader(code int) { r.code = code; r.ResponseWriter.WriteHeader(code) }

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Trace-Id")
		if id == "" || len(id) > 64 {
			id = newTraceID()
		}
		w.Header().Set("X-Trace-Id", id)
		r = r.WithContext(upstream.WithTraceID(r.Context(), id))
		rec := &statusRecorder{ResponseWriter: w, code: 200}
		start := time.Now()
		defer func() {
			if v := recover(); v != nil {
				s.Log.Error("panic", "traceId", id, "panic", v)
				s.fail(rec, r, http.StatusInternalServerError, "INTERNAL", "내부 오류가 발생했습니다", nil)
			}
			s.Log.Info("request", "traceId", id, "method", r.Method, "path", r.URL.Path, "status", rec.code, "ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(rec, r)
	})
}

func (s *Server) write(w http.ResponseWriter, r *http.Request, code int, data any, meta Meta) {
	meta.TraceID = upstream.TraceID(r.Context())
	meta.Mode = s.P.Mode
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(envelope{Data: data, Meta: meta})
}

func (s *Server) ok(w http.ResponseWriter, r *http.Request, data any) {
	s.write(w, r, http.StatusOK, data, Meta{})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, code int, errCode, msg string, details map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(envelope{Meta: Meta{TraceID: upstream.TraceID(r.Context()), Mode: s.P.Mode},
		Error: &APIError{Code: errCode, Message: msg, Details: details}})
}

// handleErr maps an error to a status code. Upstream errors are logged in
// full and shown only as service + operation, never with upstream bodies.
func (s *Server) handleErr(w http.ResponseWriter, r *http.Request, err error) {
	var ve *portal.ValidationError
	var ce *portal.ConflictError
	var fe *portal.ForbiddenError
	var ue *portal.UnprocessableError
	var up *upstream.Error
	switch {
	case errors.As(err, &ve):
		s.fail(w, r, http.StatusBadRequest, "VALIDATION", ve.Msg, nil)
	case errors.As(err, &fe):
		s.fail(w, r, http.StatusForbidden, "FORBIDDEN", fe.Msg, nil)
	case errors.As(err, &ce):
		s.fail(w, r, http.StatusConflict, "CONFLICT", ce.Msg, nil)
	case errors.As(err, &ue):
		s.fail(w, r, http.StatusUnprocessableEntity, "UNPROCESSABLE", ue.Msg, nil)
	case errors.Is(err, portal.ErrNotFound), errors.Is(err, aiapp.ErrNotFound), errors.Is(err, tumblebug.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "NOT_FOUND", "대상을 찾을 수 없습니다", nil)
	case errors.Is(err, portal.ErrNotSupported), errors.Is(err, aiapi.ErrNotEnabled):
		s.fail(w, r, http.StatusNotImplemented, "NOT_ENABLED",
			"상태를 바꾸는 요청이 꺼져 있습니다 (AI-API가 live 모드이면 AIAPI_ACTIONS=true일 때만 보냄)", nil)
	case errors.As(err, &up):
		s.Log.Warn("upstream", "traceId", upstream.TraceID(r.Context()), "err", err)
		details := map[string]any{"upstream": up.Service, "operation": up.Operation}
		if up.Timeout || errors.Is(err, context.DeadlineExceeded) {
			s.fail(w, r, http.StatusGatewayTimeout, "UPSTREAM_TIMEOUT", up.Service+"이(가) 응답하지 않습니다", details)
			return
		}
		s.fail(w, r, http.StatusBadGateway, "UPSTREAM_ERROR", up.Service+" 호출에 실패했습니다", details)
	default:
		s.Log.Error("internal", "traceId", upstream.TraceID(r.Context()), "err", err)
		s.fail(w, r, http.StatusInternalServerError, "INTERNAL", "내부 오류가 발생했습니다", nil)
	}
}

func intParam(r *http.Request, key string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

func boolParam(r *http.Request, key string) (*bool, bool) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, true
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return nil, false
	}
	return &b, true
}

// ---- handlers ----

// aiapiView is AI-API's own state, when the BFF goes through it.
type aiapiView struct {
	Mode    string `json:"mode"`
	Actions bool   `json:"actions"`
}

type statusView struct {
	Mode      string            `json:"mode"`
	AIAPI     *aiapiView        `json:"aiApi,omitempty"`
	AIAPIErr  string            `json:"aiApiError,omitempty"`
	Namespace string            `json:"namespace"`
	AIApp     *aiapp.Status     `json:"aiApp,omitempty"`
	AIAppErr  string            `json:"aiAppError,omitempty"`
	Tumblebug *tumblebug.Readyz `json:"tumblebug,omitempty"`
	TBErr     string            `json:"tumblebugError,omitempty"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	v := statusView{Mode: s.P.Mode, Namespace: s.P.NS}
	if f, ok := s.P.AI.(interface {
		FacadeStatus(context.Context) (aiapi.Status, error)
	}); ok {
		if fs, err := f.FacadeStatus(r.Context()); err == nil {
			v.AIAPI = &aiapiView{Mode: fs.Mode, Actions: fs.Actions}
		} else {
			v.AIAPIErr = "연결 실패"
			s.Log.Warn("status ai-api", "err", err)
		}
	}
	if st, err := s.P.AI.Status(r.Context()); err == nil {
		st.Semaphore.UIURL = "" // loopback address of the AI-App host, not useful to the browser
		v.AIApp = &st
	} else {
		v.AIAppErr = "연결 실패"
		s.Log.Warn("status ai-app", "err", err)
	}
	if rz, err := s.P.TB.Readyz(r.Context()); err == nil {
		v.Tumblebug = &rz
	} else {
		v.TBErr = "연결 실패"
		s.Log.Warn("status tumblebug", "err", err)
	}
	s.ok(w, r, v)
}

func (s *Server) connections(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Connections(r.Context(), r.URL.Query().Get("provider"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	n := len(out)
	s.write(w, r, http.StatusOK, out, Meta{Total: &n})
}

func (s *Server) specs(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Specs(r.Context())
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.ok(w, r, out)
}

func (s *Server) runtimes(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.AI.Runtimes(r.Context())
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.ok(w, r, out)
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	limit, ok1 := intParam(r, "limit", 50, 1, 1000)
	offset, ok2 := intParam(r, "offset", 0, 0, 1<<30)
	deployable, ok3 := boolParam(r, "deployable")
	verified, ok4 := boolParam(r, "verified")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		s.fail(w, r, http.StatusBadRequest, "VALIDATION", "limit 1~1000, offset 0 이상, deployable · verified는 true/false입니다", nil)
		return
	}
	q := r.URL.Query()
	page, err := s.P.Models(r.Context(), aiapp.ModelQuery{Task: q.Get("task"), RuntimeID: q.Get("runtimeId"),
		Deployable: deployable, Verified: verified, Limit: limit, Offset: offset}, q.Get("q"), q.Get("specId"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.write(w, r, http.StatusOK, page.Models, Meta{Total: &page.Total, Limit: &page.Limit, Offset: &page.Offset})
}

// appInfo is an AI-App application with the runtimes it can use (none = any).
type appInfo struct {
	aiapp.App
	Runtimes []string `json:"runtimes,omitempty"`
}

func (s *Server) apps(w http.ResponseWriter, r *http.Request) {
	apps, err := s.P.AI.Apps(r.Context())
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	out := make([]appInfo, 0, len(apps))
	for _, a := range apps {
		out = append(out, appInfo{App: a, Runtimes: portal.AppRuntimes(a.Name)})
	}
	s.ok(w, r, out)
}

func (s *Server) services(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Services(r.Context())
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	if out == nil {
		out = []portal.Service{}
	}
	n := len(out)
	s.write(w, r, http.StatusOK, out, Meta{Total: &n})
}

func (s *Server) service(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Service(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.ok(w, r, out)
}

func (s *Server) endpoints(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Service(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.ok(w, r, out.Endpoints)
}

// apiKey gives the whole inference API key, which an application such as
// Dify needs when the model is registered in it. It is a POST so nothing
// prefetches or caches it; the response says no-store, and the log records
// who asked (trace) but never the key.
func (s *Server) apiKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	key, err := s.P.APIKey(r.Context(), id)
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	if key == "" {
		s.fail(w, r, http.StatusNotFound, "NOT_FOUND", "API Key가 없는 추론 서비스입니다 (Ollama는 키를 쓰지 않음)", nil)
		return
	}
	s.Log.Info("api key shown", "traceId", upstream.TraceID(r.Context()), "service", id)
	w.Header().Set("Cache-Control", "no-store")
	s.ok(w, r, map[string]string{"apiKey": key})
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Logs(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	tail, ok := intParam(r, "tail", 200, 1, 5000)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "VALIDATION", "tail은 1~5000입니다", nil)
		return
	}
	for i := range out {
		for j := range out[i].Nodes {
			for k := range out[i].Nodes[j].Steps {
				st := &out[i].Nodes[j].Steps[k]
				st.Output = maskLines(lastN(st.Output, tail))
			}
		}
	}
	s.ok(w, r, out)
}

func lastN(xs []string, n int) []string {
	if len(xs) <= n {
		return xs
	}
	return xs[len(xs)-n:]
}

// maskLines hides values that look like keys or tokens in playbook output
// (an install script may print HF_TOKEN or an API key).
func maskLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = secretPattern.ReplaceAllStringFunc(l, func(m string) string {
			sub := secretPattern.FindStringSubmatch(m)
			return sub[1] + portal.MaskKey(sub[2])
		})
	}
	return out
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func (s *Server) createService(w http.ResponseWriter, r *http.Request) {
	var req portal.CreateRequest
	if err := decodeJSON(r, &req); err != nil {
		s.fail(w, r, http.StatusBadRequest, "VALIDATION", "요청 본문이 올바른 JSON이 아닙니다", nil)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	t, err := s.P.CreateService(r.Context(), req, r.Header.Get("Idempotency-Key"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.Log.Info("audit", "traceId", upstream.TraceID(r.Context()), "action", "service.create", "target", t.ServiceID, "task", t.ID)
	s.write(w, r, http.StatusAccepted, t, Meta{})
}

func (s *Server) layerAction(w http.ResponseWriter, r *http.Request) {
	s.runAction(w, r, r.PathValue("layer"), r.PathValue("action"))
}

// deleteService starts the deletion task of a service the portal made.
func (s *Server) deleteService(w http.ResponseWriter, r *http.Request) {
	t, err := s.P.DeleteService(r.Context(), r.PathValue("id"))
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.Log.Info("audit", "traceId", upstream.TraceID(r.Context()), "action", "service.delete", "target", t.ServiceID, "task", t.ID)
	s.write(w, r, http.StatusAccepted, t, Meta{})
}

func (s *Server) allAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { s.runAction(w, r, "all", action) }
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request, layer, action string) {
	t, err := s.P.LayerAction(r.Context(), r.PathValue("id"), layer, action)
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	s.Log.Info("audit", "traceId", upstream.TraceID(r.Context()), "action", "layer."+layer+"."+action, "target", t.ServiceID, "task", t.ID)
	s.write(w, r, http.StatusAccepted, t, Meta{})
}

func (s *Server) instances(w http.ResponseWriter, r *http.Request) {
	out, err := s.P.Instances(r.Context())
	if err != nil {
		s.handleErr(w, r, err)
		return
	}
	n := len(out)
	s.write(w, r, http.StatusOK, out, Meta{Total: &n})
}

func (s *Server) tasks(w http.ResponseWriter, r *http.Request) {
	out := s.P.Tasks.List(r.URL.Query().Get("serviceId"))
	if out == nil {
		out = []portal.Task{}
	}
	s.ok(w, r, out)
}

func (s *Server) task(w http.ResponseWriter, r *http.Request) {
	t, ok := s.P.Tasks.Get(r.PathValue("id"))
	if !ok {
		s.fail(w, r, http.StatusNotFound, "NOT_FOUND", "작업을 찾을 수 없습니다", nil)
		return
	}
	s.ok(w, r, t)
}
