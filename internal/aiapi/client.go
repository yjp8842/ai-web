// Package aiapi is the portal BFF's client of AI-API, the open API Facade
// (/v1/infra/* for CB-Tumblebug, /v1/app/* for AI-App). It implements the
// reader and writer interfaces the portal and the executor use, so they do
// not know whether the data comes from the Facade or the mock world. The BFF
// holds no framework credentials; AI-API does.
package aiapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

// CreateTimeout bounds adding a node group, which AI-API answers only once
// CB-Tumblebug has provisioned the VM.
const CreateTimeout = 35 * time.Minute

type Client struct {
	base    string
	timeout time.Duration
	http    *http.Client
}

func NewClient(base string, timeout time.Duration) *Client {
	return &Client{base: strings.TrimRight(base, "/"), timeout: timeout, http: &http.Client{}}
}

type envelope struct {
	Data  json.RawMessage `json:"data"`
	Meta  meta            `json:"meta"`
	Error *struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

type meta struct {
	Total  *int `json:"total"`
	Limit  *int `json:"limit"`
	Offset *int `json:"offset"`
}

// ErrNotEnabled is AI-API refusing a write (AIAPI_MODE=live, reads only).
var ErrNotEnabled = errors.New("ai-api: state-changing requests are off")

// do sends one request and decodes the envelope's data into out. notFound
// is the error a 404 becomes, so callers keep using tumblebug.ErrNotFound and
// aiapp.ErrNotFound.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, q url.Values, in, out any, notFound error) (meta, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return meta{}, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return meta{}, err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if id := upstream.TraceID(ctx); id != "" {
		req.Header.Set("X-Trace-Id", id) // AI-API carries the same trace to the frameworks
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return meta{}, upstream.Wrap("ai-api", path, 0, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return meta{}, upstream.Wrap("ai-api", path, resp.StatusCode, err)
	}
	var e envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return meta{}, upstream.Wrap("ai-api", path, resp.StatusCode, fmt.Errorf("not an envelope: %w", err))
	}
	if e.Error != nil || resp.StatusCode >= 300 {
		return e.Meta, apiError(path, resp.StatusCode, e, notFound)
	}
	if out != nil && len(e.Data) > 0 && string(e.Data) != "null" {
		if err := json.Unmarshal(e.Data, out); err != nil {
			return e.Meta, upstream.Wrap("ai-api", path, resp.StatusCode, fmt.Errorf("decode: %w", err))
		}
	}
	return e.Meta, nil
}

// apiError turns an AI-API error into what the portal already handles: a
// not-found sentinel, ErrNotEnabled, or an upstream.Error that names the
// framework behind the Facade and keeps its message for the task.
func apiError(path string, status int, e envelope, notFound error) error {
	code, msg, service := "", "", "ai-api"
	if e.Error != nil {
		code, msg = e.Error.Code, e.Error.Message
		if s, ok := e.Error.Details["upstream"].(string); ok && s != "" {
			service = s
		}
		if m, ok := e.Error.Details["message"].(string); ok && m != "" {
			msg = m
		}
	}
	switch {
	case status == http.StatusNotFound || code == "NOT_FOUND":
		if notFound != nil {
			return notFound
		}
	case status == http.StatusNotImplemented || code == "NOT_ENABLED":
		return ErrNotEnabled
	}
	ue := upstream.Wrap(service, path, status, fmt.Errorf("%s %s", strconv.Itoa(status), code)).(*upstream.Error)
	ue.Timeout = status == http.StatusGatewayTimeout || code == "UPSTREAM_TIMEOUT"
	if code == "UPSTREAM_REJECTED" || code == "VALIDATION" || status == http.StatusConflict {
		ue.Message = msg
	}
	return ue
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any, notFound error) (meta, error) {
	return c.do(ctx, c.timeout, http.MethodGet, path, q, nil, out, notFound)
}

func nsQuery(ns string) url.Values {
	if ns == "" {
		return nil
	}
	return url.Values{"ns": {ns}}
}

// ---- status ----

// Status is AI-API's own state with the two frameworks behind it.
type Status struct {
	Mode      string            `json:"mode"`
	Actions   bool              `json:"actions"`
	Namespace string            `json:"namespace"`
	Infra     *tumblebug.Readyz `json:"infra"`
	InfraErr  string            `json:"infraError"`
	App       *aiapp.Status     `json:"app"`
	AppErr    string            `json:"appError"`
}

func (c *Client) FacadeStatus(ctx context.Context) (Status, error) {
	var s Status
	_, err := c.get(ctx, "/v1/status", nil, &s, nil)
	return s, err
}

// ActionsEnabled says whether AI-API sends state-changing requests.
func (c *Client) ActionsEnabled(ctx context.Context) (bool, error) {
	s, err := c.FacadeStatus(ctx)
	return s.Actions, err
}

// ---- tumblebug.Reader / Writer ----

func (c *Client) Readyz(ctx context.Context) (tumblebug.Readyz, error) {
	s, err := c.FacadeStatus(ctx)
	if err != nil {
		return tumblebug.Readyz{}, err
	}
	if s.Infra == nil {
		return tumblebug.Readyz{}, upstream.Wrap("tumblebug", "/readyz", 0, errors.New(s.InfraErr))
	}
	return *s.Infra, nil
}

func (c *Client) ConnConfigs(ctx context.Context) ([]tumblebug.ConnConfig, error) {
	var out []tumblebug.ConnConfig
	_, err := c.get(ctx, "/v1/infra/connections", nil, &out, nil)
	return out, err
}

func (c *Client) Nodes(ctx context.Context, ns string) ([]tumblebug.Node, error) {
	var out []tumblebug.Node
	_, err := c.get(ctx, "/v1/infra/nodes", nsQuery(ns), &out, nil)
	return out, err
}

func (c *Client) Spec(ctx context.Context, specID string) (tumblebug.Spec, error) {
	var s tumblebug.Spec
	_, err := c.get(ctx, "/v1/infra/specs/"+url.PathEscape(specID), nil, &s, tumblebug.ErrNotFound)
	return s, err
}

func infraPath(infra string) string { return "/v1/infra/infras/" + url.PathEscape(infra) }

func (c *Client) Node(ctx context.Context, ns, infra, node string) (tumblebug.Node, error) {
	var n tumblebug.Node
	_, err := c.get(ctx, infraPath(infra)+"/nodes/"+url.PathEscape(node), nsQuery(ns), &n, tumblebug.ErrNotFound)
	if err == nil && n.InfraID == "" {
		n.InfraID = infra // an AI-API before the fix passed CB-Tumblebug's answer without it
	}
	return n, err
}

func (c *Client) ReviewNodeGroup(ctx context.Context, ns, infra string, r tumblebug.NodeGroupReq) (tumblebug.NodeGroupReview, error) {
	var rv tumblebug.NodeGroupReview
	_, err := c.do(ctx, c.timeout*4, http.MethodPost, infraPath(infra)+"/node-groups/review", nsQuery(ns), r, &rv, tumblebug.ErrNotFound)
	return rv, err
}

func (c *Client) AddNodeGroup(ctx context.Context, ns, infra string, r tumblebug.NodeGroupReq) error {
	_, err := c.do(ctx, CreateTimeout, http.MethodPost, infraPath(infra)+"/node-groups", nsQuery(ns), r, nil, tumblebug.ErrNotFound)
	return err
}

func (c *Client) ControlNode(ctx context.Context, ns, infra, node, action string) error {
	_, err := c.do(ctx, c.timeout*4, http.MethodPost, infraPath(infra)+"/nodes/"+url.PathEscape(node)+"/"+url.PathEscape(action), nsQuery(ns), nil, nil, tumblebug.ErrNotFound)
	return err
}

func (c *Client) DeleteNode(ctx context.Context, ns, infra, node string) error {
	_, err := c.do(ctx, c.timeout*4, http.MethodDelete, infraPath(infra)+"/nodes/"+url.PathEscape(node), nsQuery(ns), nil, nil, tumblebug.ErrNotFound)
	return err
}

// DeleteNodeGroupSecurityGroup is DELETE …/node-groups/{group}/security-group,
// which AI-API refuses (409) while the group has a node.
func (c *Client) DeleteNodeGroupSecurityGroup(ctx context.Context, ns, infra, group string) error {
	_, err := c.do(ctx, c.timeout*4, http.MethodDelete, infraPath(infra)+"/node-groups/"+url.PathEscape(group)+"/security-group", nsQuery(ns), nil, nil, tumblebug.ErrNotFound)
	return err
}

// DeleteFailedNode is DELETE …/nodes/{node}?force=true, which AI-API allows
// only on a node in Failed.
func (c *Client) DeleteFailedNode(ctx context.Context, ns, infra, node string) error {
	q := nsQuery(ns)
	if q == nil {
		q = url.Values{}
	}
	q.Set("force", "true")
	_, err := c.do(ctx, c.timeout*4, http.MethodDelete, infraPath(infra)+"/nodes/"+url.PathEscape(node), q, nil, nil, tumblebug.ErrNotFound)
	return err
}

// ---- aiapp.Reader / Writer ----

func (c *Client) Status(ctx context.Context) (aiapp.Status, error) {
	s, err := c.FacadeStatus(ctx)
	if err != nil {
		return aiapp.Status{}, err
	}
	if s.App == nil {
		return aiapp.Status{}, upstream.Wrap("ai-app", "/status", 0, errors.New(s.AppErr))
	}
	return *s.App, nil
}

func (c *Client) Runtimes(ctx context.Context) ([]aiapp.Runtime, error) {
	var out []aiapp.Runtime
	_, err := c.get(ctx, "/v1/app/runtimes", nil, &out, nil)
	return out, err
}

func (c *Client) Models(ctx context.Context, mq aiapp.ModelQuery) (aiapp.ModelList, error) {
	q := url.Values{}
	if mq.Task != "" {
		q.Set("task", mq.Task)
	}
	if mq.RuntimeID != "" {
		q.Set("runtimeId", mq.RuntimeID)
	}
	if mq.Deployable != nil {
		q.Set("deployable", strconv.FormatBool(*mq.Deployable))
	}
	if mq.Verified != nil {
		q.Set("verified", strconv.FormatBool(*mq.Verified))
	}
	if mq.Limit > 0 {
		q.Set("limit", strconv.Itoa(mq.Limit))
	}
	if mq.Offset > 0 {
		q.Set("offset", strconv.Itoa(mq.Offset))
	}
	var l aiapp.ModelList
	m, err := c.get(ctx, "/v1/app/models", q, &l.Models, nil)
	if m.Total != nil {
		l.Total = *m.Total
	}
	if m.Limit != nil {
		l.Limit = *m.Limit
	}
	if m.Offset != nil {
		l.Offset = *m.Offset
	}
	return l, err
}

func (c *Client) Model(ctx context.Context, id string) (aiapp.Model, error) {
	var m aiapp.Model
	_, err := c.get(ctx, "/v1/app/models/"+url.PathEscape(id), nil, &m, aiapp.ErrNotFound)
	return m, err
}

func (c *Client) Apps(ctx context.Context) ([]aiapp.App, error) {
	var out []aiapp.App
	_, err := c.get(ctx, "/v1/app/apps", nil, &out, nil)
	return out, err
}

func (c *Client) Deployments(ctx context.Context, ns string) ([]aiapp.Deployment, error) {
	var out []aiapp.Deployment
	_, err := c.get(ctx, "/v1/app/deployments", nsQuery(ns), &out, nil)
	return out, err
}

func depPath(id string) string { return "/v1/app/deployments/" + url.PathEscape(id) }

func (c *Client) Deployment(ctx context.Context, id string) (aiapp.Deployment, error) {
	var d aiapp.Deployment
	_, err := c.get(ctx, depPath(id), nil, &d, aiapp.ErrNotFound)
	return d, err
}

func (c *Client) Progress(ctx context.Context, id string) (aiapp.Progress, error) {
	var p aiapp.Progress
	_, err := c.get(ctx, depPath(id)+"/progress", nil, &p, aiapp.ErrNotFound)
	return p, err
}

func (c *Client) Logs(ctx context.Context, id string) (aiapp.Logs, error) {
	var l aiapp.Logs
	_, err := c.get(ctx, depPath(id)+"/logs", url.Values{"tail": {"5000"}}, &l, aiapp.ErrNotFound)
	return l, err
}

func (c *Client) Endpoints(ctx context.Context, ns string) ([]aiapp.Endpoint, error) {
	var out []aiapp.Endpoint
	_, err := c.get(ctx, "/v1/app/endpoints", nsQuery(ns), &out, nil)
	return out, err
}

func (c *Client) CreateDeployment(ctx context.Context, body aiapp.NewDeployment) (aiapp.Deployment, error) {
	var d aiapp.Deployment
	_, err := c.do(ctx, c.timeout, http.MethodPost, "/v1/app/deployments", nil, body, &d, aiapp.ErrNotFound)
	return d, err
}

func (c *Client) Redeploy(ctx context.Context, id string, env map[string]string) (aiapp.Deployment, error) {
	var d aiapp.Deployment
	body := map[string]any{}
	if len(env) > 0 {
		body["env"] = env
	}
	_, err := c.do(ctx, c.timeout, http.MethodPost, depPath(id)+"/redeploy", nil, body, &d, aiapp.ErrNotFound)
	return d, err
}

func (c *Client) DeleteDeployment(ctx context.Context, id string) error {
	_, err := c.do(ctx, c.timeout, http.MethodDelete, depPath(id), nil, nil, nil, aiapp.ErrNotFound)
	return err
}

func (c *Client) APIKey(ctx context.Context, ns, infra, node string) (string, error) {
	var out struct {
		APIKey string `json:"apiKey"`
	}
	_, err := c.do(ctx, c.timeout, http.MethodPost, "/v1/app/endpoints/api-key", nsQuery(ns),
		map[string]string{"infraId": infra, "nodeId": node}, &out, aiapp.ErrNotFound)
	if errors.Is(err, aiapp.ErrNotFound) {
		return "", nil // no key (Ollama) or no inference service
	}
	return out.APIKey, err
}

var (
	_ tumblebug.Reader = (*Client)(nil)
	_ tumblebug.Writer = (*Client)(nil)
	_ aiapp.Reader     = (*Client)(nil)
	_ aiapp.Writer     = (*Client)(nil)
)
