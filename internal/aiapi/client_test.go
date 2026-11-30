package aiapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ai-web/internal/aiapi"
	"ai-web/internal/aiapp"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

// facade answers like AI-API: every body an envelope.
func facade(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-Trace-Id") != "trace-1" {
			t.Errorf("%s %s: trace id not forwarded", r.Method, r.URL.Path)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/status":
			_, _ = w.Write([]byte(`{"data":{"mode":"live","actions":false,"infra":{"ready":true},"appError":"연결 실패"},"meta":{"traceId":"trace-1"},"error":null}`))
		case "GET /v1/infra/nodes":
			if r.URL.Query().Get("ns") != "gpu-vm" {
				t.Errorf("nodes: ns not passed")
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"aws-2","infraId":"gpu-vm","status":"Running"}],"meta":{"traceId":"trace-1","total":1},"error":null}`))
		case "GET /v1/infra/specs/nope":
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"data":null,"meta":{"traceId":"trace-1"},"error":{"code":"NOT_FOUND","message":"대상을 찾을 수 없습니다"}}`))
		case "GET /v1/app/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}],"meta":{"traceId":"trace-1","total":439,"limit":1,"offset":0},"error":null}`))
		case "POST /v1/app/deployments":
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"data":null,"meta":{"traceId":"trace-1"},"error":{"code":"UPSTREAM_REJECTED","message":"artifact does not run on vllm","details":{"upstream":"ai-app"}}}`))
		case "POST /v1/infra/infras/gpu-vm/node-groups":
			w.WriteHeader(501)
			_, _ = w.Write([]byte(`{"data":null,"meta":{"traceId":"trace-1"},"error":{"code":"NOT_ENABLED","message":"off"}}`))
		case "POST /v1/app/deployments/d1/redeploy":
			if b := readBody(r); !strings.Contains(b, `"MODEL_BASE_URL":"http://x/v1"`) {
				t.Errorf("redeploy body: %s", b)
			}
			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"data":{"id":"d2","status":"pending"},"meta":{"traceId":"trace-1"},"error":null}`))
		case "POST /v1/app/endpoints/api-key":
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"data":null,"meta":{"traceId":"trace-1"},"error":{"code":"NOT_FOUND","message":"no key"}}`))
		case "GET /v1/infra/connections":
			w.WriteHeader(502)
			_, _ = w.Write([]byte(`{"data":null,"meta":{"traceId":"trace-1"},"error":{"code":"UPSTREAM_ERROR","message":"tumblebug 호출에 실패했습니다","details":{"upstream":"tumblebug"}}}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func readBody(r *http.Request) string {
	b := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			return b.String()
		}
	}
}

func TestClient(t *testing.T) {
	c := aiapi.NewClient(facade(t).URL, 5*time.Second)
	ctx := upstream.WithTraceID(context.Background(), "trace-1")

	if on, err := c.ActionsEnabled(ctx); err != nil || on {
		t.Errorf("actions: %v %v", on, err)
	}
	if rz, err := c.Readyz(ctx); err != nil || !rz.Ready {
		t.Errorf("readyz: %+v %v", rz, err)
	}
	if _, err := c.Status(ctx); err == nil {
		t.Error("AI-App unreachable behind the Facade should be an error")
	}
	if ns, err := c.Nodes(ctx, "gpu-vm"); err != nil || len(ns) != 1 || ns[0].ID != "aws-2" {
		t.Errorf("nodes: %+v %v", ns, err)
	}
	if _, err := c.Spec(ctx, "nope"); !errors.Is(err, tumblebug.ErrNotFound) {
		t.Errorf("a 404 should be tumblebug.ErrNotFound, got %v", err)
	}
	if l, err := c.Models(ctx, aiapp.ModelQuery{Limit: 1}); err != nil || l.Total != 439 || len(l.Models) != 1 {
		t.Errorf("models: %+v %v", l, err)
	}
	_, err := c.CreateDeployment(ctx, aiapp.NewDeployment{Type: "inference"})
	var ue *upstream.Error
	if !errors.As(err, &ue) || ue.Service != "ai-app" || ue.Status != 422 || upstream.MessageOf(err) != "artifact does not run on vllm" {
		t.Errorf("a refused deployment should keep AI-App's message: %v", err)
	}
	if err := c.AddNodeGroup(ctx, "gpu-vm", "gpu-vm", tumblebug.NodeGroupReq{Name: "a"}); !errors.Is(err, aiapi.ErrNotEnabled) {
		t.Errorf("writes off should be ErrNotEnabled, got %v", err)
	}
	if d, err := c.Redeploy(ctx, "d1", map[string]string{"MODEL_BASE_URL": "http://x/v1"}); err != nil || d.ID != "d2" {
		t.Errorf("redeploy: %+v %v", d, err)
	}
	if k, err := c.APIKey(ctx, "gpu-vm", "gpu-vm", "azure-1"); err != nil || k != "" {
		t.Errorf("no key should be empty, not an error: %q %v", k, err)
	}
	if _, err := c.ConnConfigs(ctx); !errors.As(err, &ue) || ue.Service != "tumblebug" || ue.Status != 502 {
		t.Errorf("a failing framework should name it: %v", err)
	}
}

// A failed node's record goes with force=true (and the node's own ns);
// a plain delete does not send it.
func TestDeleteFailedNodeSendsForce(t *testing.T) {
	var seen []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path+"?"+r.URL.Query().Encode())
		_, _ = w.Write([]byte(`{"data":{"nodeId":"svc-a-1"},"meta":{"traceId":"t"},"error":null}`))
	}))
	defer s.Close()
	c := aiapi.NewClient(s.URL, 5*time.Second)
	ctx := context.Background()
	if err := c.DeleteNode(ctx, "gpu-vm", "gpu-vm", "svc-a-1"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFailedNode(ctx, "gpu-vm", "gpu-vm", "svc-a-1"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteNodeGroupSecurityGroup(ctx, "gpu-vm", "gpu-vm", "svc-a"); err != nil {
		t.Fatal(err)
	}
	want := "DELETE /v1/infra/infras/gpu-vm/nodes/svc-a-1?ns=gpu-vm\nDELETE /v1/infra/infras/gpu-vm/nodes/svc-a-1?force=true&ns=gpu-vm\nDELETE /v1/infra/infras/gpu-vm/node-groups/svc-a/security-group?ns=gpu-vm"
	if got := strings.Join(seen, "\n"); got != want {
		t.Errorf("calls:\n%s", got)
	}
}
