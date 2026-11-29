// Package mock is an in-memory CB-Tumblebug and AI-App. It starts from the
// responses saved from the integration VM (testdata/fixtures) and can be
// changed by the mock executor, so the portal can show deployments and
// layer control without touching any real server.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/tumblebug"
)

type World struct {
	mu sync.RWMutex

	readyz      tumblebug.Readyz
	connConfigs []tumblebug.ConnConfig
	nodes       []tumblebug.Node
	specs       map[string]tumblebug.Spec

	status      aiapp.Status
	runtimes    []aiapp.Runtime
	models      []aiapp.Model
	apps        []aiapp.App
	deployments []aiapp.Deployment
	endpoints   []aiapp.Endpoint
	progress    map[string]aiapp.Progress
	logs        map[string]aiapp.Logs
}

func readJSON(dir fs.FS, name string, out any) error {
	b, err := fs.ReadFile(dir, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Load builds a World from a fixtures file system.
func Load(dir fs.FS, ns string) (*World, error) {
	w := &World{specs: map[string]tumblebug.Spec{}, progress: map[string]aiapp.Progress{}, logs: map[string]aiapp.Logs{}}

	if err := readJSON(dir, "tb-readyz.json", &w.readyz); err != nil {
		return nil, err
	}
	var cc struct {
		ConnectionConfig []tumblebug.ConnConfig `json:"connectionconfig"`
	}
	if err := readJSON(dir, "tb-connConfig.json", &cc); err != nil {
		return nil, err
	}
	w.connConfigs = cc.ConnectionConfig
	var nodes struct {
		Node []tumblebug.Node `json:"node"`
	}
	if err := readJSON(dir, "tb-ns_"+ns+"_resources_node.json", &nodes); err != nil {
		return nil, err
	}
	w.nodes = nodes.Node
	specFiles, _ := fs.Glob(dir, "tb-spec_*.json")
	for _, f := range specFiles {
		var s tumblebug.Spec
		if err := readJSON(dir, f, &s); err != nil {
			return nil, err
		}
		w.specs[s.ID] = s
	}

	if err := readJSON(dir, "aiapp-status.json", &w.status); err != nil {
		return nil, err
	}
	var rt struct {
		Runtimes []aiapp.Runtime `json:"runtimes"`
	}
	if err := readJSON(dir, "aiapp-runtimes.json", &rt); err != nil {
		return nil, err
	}
	w.runtimes = rt.Runtimes
	var ml aiapp.ModelList
	if err := readJSON(dir, "aiapp-models.json", &ml); err != nil {
		return nil, err
	}
	var seed aiapp.ModelList
	if err := readJSON(dir, "aiapp-models-seed.json", &seed); err == nil {
		w.models = append(w.models, seed.Models...)
	}
	w.models = append(w.models, ml.Models...)
	var apps struct {
		Apps []aiapp.App `json:"apps"`
	}
	if err := readJSON(dir, "aiapp-apps.json", &apps); err != nil {
		return nil, err
	}
	w.apps = apps.Apps
	var deps struct {
		Deployments []aiapp.Deployment `json:"deployments"`
	}
	if err := readJSON(dir, "aiapp-deployments.json", &deps); err != nil {
		return nil, err
	}
	w.deployments = deps.Deployments
	var eps struct {
		Endpoints []aiapp.Endpoint `json:"endpoints"`
	}
	if err := readJSON(dir, "aiapp-endpoints.json", &eps); err != nil {
		return nil, err
	}
	w.endpoints = eps.Endpoints
	var p aiapp.Progress
	if err := readJSON(dir, "aiapp-deployments_sample_progress.json", &p); err == nil {
		w.progress[p.ID] = p
	}
	var l aiapp.Logs
	if err := readJSON(dir, "aiapp-deployments_sample_logs.json", &l); err == nil {
		w.logs[l.ID] = l
	}
	return w, nil
}

// ---- tumblebug.Reader ----

func (w *World) Readyz(context.Context) (tumblebug.Readyz, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.readyz, nil
}

func (w *World) ConnConfigs(context.Context) ([]tumblebug.ConnConfig, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return append([]tumblebug.ConnConfig(nil), w.connConfigs...), nil
}

func (w *World) Nodes(context.Context, string) ([]tumblebug.Node, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return append([]tumblebug.Node(nil), w.nodes...), nil
}

func (w *World) Spec(_ context.Context, id string) (tumblebug.Spec, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	s, ok := w.specs[id]
	if !ok {
		return s, tumblebug.ErrNotFound
	}
	return s, nil
}

// TB is the Tumblebug side of the world, for use as a tumblebug.Reader.
func (w *World) TB() tumblebug.Reader { return tbView{w} }

// AI is the AI-App side of the world, for use as an aiapp.Reader.
func (w *World) AI() aiapp.Reader { return aiView{w} }

type tbView struct{ w *World }

func (v tbView) Readyz(ctx context.Context) (tumblebug.Readyz, error) { return v.w.Readyz(ctx) }
func (v tbView) ConnConfigs(ctx context.Context) ([]tumblebug.ConnConfig, error) {
	return v.w.ConnConfigs(ctx)
}
func (v tbView) Nodes(ctx context.Context, ns string) ([]tumblebug.Node, error) {
	return v.w.Nodes(ctx, ns)
}
func (v tbView) Spec(ctx context.Context, id string) (tumblebug.Spec, error) {
	return v.w.Spec(ctx, id)
}

type aiView struct{ w *World }

// SetDryRun switches the AI-App dry-run flag the mock reports.
func (w *World) SetDryRun(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.status.DryRun = on
}

func (v aiView) Status(context.Context) (aiapp.Status, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	return v.w.status, nil
}

func (v aiView) Runtimes(context.Context) ([]aiapp.Runtime, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	return append([]aiapp.Runtime(nil), v.w.runtimes...), nil
}

func hasVerified(m aiapp.Model) bool {
	for _, a := range m.Artifacts {
		for _, r := range a.Runtimes {
			if r.VerifiedAt != "" {
				return true
			}
		}
	}
	return false
}

func (v aiView) Models(_ context.Context, q aiapp.ModelQuery) (aiapp.ModelList, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	var out []aiapp.Model
	for _, m := range v.w.models {
		if q.Task != "" && !contains(m.Tasks, q.Task) {
			continue
		}
		if q.Deployable != nil && m.Deployable != *q.Deployable {
			continue
		}
		if q.Verified != nil && hasVerified(m) != *q.Verified {
			continue
		}
		if q.RuntimeID != "" && !modelHasRuntime(m, q.RuntimeID) {
			continue
		}
		out = append(out, m)
	}
	total := len(out)
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	start := min(q.Offset, total)
	end := min(start+limit, total)
	return aiapp.ModelList{Models: out[start:end], Total: total, Limit: limit, Offset: q.Offset}, nil
}

func (v aiView) Model(_ context.Context, id string) (aiapp.Model, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	for _, m := range v.w.models {
		if m.ID == id {
			return m, nil
		}
	}
	return aiapp.Model{}, aiapp.ErrNotFound
}

func modelHasRuntime(m aiapp.Model, id string) bool {
	for _, a := range m.Artifacts {
		for _, r := range a.Runtimes {
			if r.RuntimeID == id {
				return true
			}
		}
	}
	return false
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (v aiView) Apps(context.Context) ([]aiapp.App, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	return append([]aiapp.App(nil), v.w.apps...), nil
}

func (v aiView) Deployments(context.Context, string) ([]aiapp.Deployment, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	out := append([]aiapp.Deployment(nil), v.w.deployments...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

func (v aiView) Deployment(_ context.Context, id string) (aiapp.Deployment, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	for _, d := range v.w.deployments {
		if d.ID == id {
			return d, nil
		}
	}
	return aiapp.Deployment{}, aiapp.ErrNotFound
}

// Progress returns the saved progress for the sample deployment and a
// progress computed from the record for every other one.
func (v aiView) Progress(ctx context.Context, id string) (aiapp.Progress, error) {
	v.w.mu.RLock()
	p, ok := v.w.progress[id]
	v.w.mu.RUnlock()
	if ok {
		return p, nil
	}
	d, err := v.Deployment(ctx, id)
	if err != nil {
		return aiapp.Progress{}, err
	}
	done := !inProgress(d.Status)
	p = aiapp.Progress{ID: d.ID, Type: d.Type, Status: d.Status, Done: done, Running: d.Status == "running",
		CreatedAt: d.CreatedAt, FinishedAt: d.FinishedAt}
	for _, n := range d.Nodes {
		np := aiapp.NodeProgress{Target: n.Target, Status: n.Status, Done: done, Phase: n.Phase, Error: n.Error, StepsTotal: 2}
		if done && n.Status == "running" {
			np.StepsDone = 2
		}
		p.Nodes = append(p.Nodes, np)
	}
	return p, nil
}

func inProgress(status string) bool {
	return status == "pending" || status == "deploying" || status == "removing"
}

func (v aiView) Logs(ctx context.Context, id string) (aiapp.Logs, error) {
	v.w.mu.RLock()
	l, ok := v.w.logs[id]
	v.w.mu.RUnlock()
	if ok {
		return l, nil
	}
	d, err := v.Deployment(ctx, id)
	if err != nil {
		return aiapp.Logs{}, err
	}
	l = aiapp.Logs{ID: d.ID, Status: d.Status}
	for _, n := range d.Nodes {
		l.Nodes = append(l.Nodes, aiapp.LogNode{Target: n.Target, Status: n.Status,
			Steps: []aiapp.LogStep{{Playbook: "(mock)", Status: n.Status, Output: []string{"mock 모드: 실제 Semaphore 로그가 없습니다"}}}})
	}
	return l, nil
}

func (v aiView) Endpoints(context.Context, string) ([]aiapp.Endpoint, error) {
	v.w.mu.RLock()
	defer v.w.mu.RUnlock()
	nodeStatus := map[string]tumblebug.Node{}
	for _, n := range v.w.nodes {
		nodeStatus[n.InfraID+"/"+n.ID] = n
	}
	out := make([]aiapp.Endpoint, 0, len(v.w.endpoints))
	for _, e := range v.w.endpoints {
		// Like AI-App: read the node now and give an address only when Running.
		if n, ok := nodeStatus[e.InfraID+"/"+e.NodeID]; ok {
			e.NodeStatus = n.Status
			e.Available = n.Status == "Running"
			if e.Available {
				e.Host = n.PublicIP
			} else {
				e.Host, e.URL, e.HealthURL, e.URLs = "", "", "", nil
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// ---- mutation (used only by the mock executor) ----

func (w *World) AddNode(n tumblebug.Node, s tumblebug.Spec) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nodes = append(w.nodes, n)
	if s.ID != "" {
		w.specs[s.ID] = s
	}
}

func (w *World) SetNodeStatus(infraID, nodeID, status string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.nodes {
		if w.nodes[i].InfraID == infraID && w.nodes[i].ID == nodeID {
			w.nodes[i].Status = status
		}
	}
}

// SetNodeRunning marks a node Running, clears its target action and, when ip
// is given, sets the public IP (a resumed VM may come back with a new one).
func (w *World) SetNodeRunning(infraID, nodeID, ip string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.nodes {
		if w.nodes[i].InfraID == infraID && w.nodes[i].ID == nodeID {
			w.nodes[i].Status, w.nodes[i].TargetStatus, w.nodes[i].TargetAction = "Running", "None", "None"
			if ip != "" {
				w.nodes[i].PublicIP = ip
			}
		}
	}
}

func (w *World) Node(infraID, nodeID string) (tumblebug.Node, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, n := range w.nodes {
		if n.InfraID == infraID && n.ID == nodeID {
			return n, true
		}
	}
	return tumblebug.Node{}, false
}

func (w *World) AddDeployment(d aiapp.Deployment) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.deployments = append(w.deployments, d)
}

// SetDeployment updates a deployment's status and its node's phase, and keeps
// a progress record that the progress API returns.
func (w *World) SetDeployment(id, status, phase, currentTask string, stepsDone int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for i := range w.deployments {
		d := &w.deployments[i]
		if d.ID != id {
			continue
		}
		d.Status = status
		if !inProgress(status) {
			d.FinishedAt = now
		}
		// Copy on write: readers hold the old slice while they encode it.
		nodes := append([]aiapp.DeploymentNode(nil), d.Nodes...)
		for j := range nodes {
			nodes[j].Status = status
			nodes[j].Phase = phase
		}
		d.Nodes = nodes
		done := !inProgress(status)
		p := aiapp.Progress{ID: d.ID, Type: d.Type, Status: status, Done: done, Running: status == "running",
			CreatedAt: d.CreatedAt, FinishedAt: d.FinishedAt}
		for _, n := range d.Nodes {
			p.Nodes = append(p.Nodes, aiapp.NodeProgress{Target: n.Target, Status: status, Done: done, Phase: phase,
				PhaseStartedAt: now, StepsDone: stepsDone, StepsTotal: 2,
				Step: &aiapp.ProgressStep{Playbook: playbookFor(phase, d.Type), Status: stepStatus(status), CurrentTask: currentTask}})
		}
		w.progress[id] = p
	}
}

func playbookFor(phase, typ string) string {
	switch phase {
	case "install-docker":
		return "install-docker.yml"
	case "compose-down":
		return "compose-down.yml"
	}
	if typ == "app" {
		return "copy-and-run.yml"
	}
	return "compose-up.yml"
}

func stepStatus(status string) string {
	switch status {
	case "running", "removed":
		return "success"
	case "failed":
		return "error"
	}
	return "running"
}

// UpsertEndpoint puts an endpoint on a node, replacing any with the same work key.
func (w *World) UpsertEndpoint(e aiapp.Endpoint) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, old := range w.endpoints {
		if old.InfraID == e.InfraID && old.NodeID == e.NodeID && old.WorkKey == e.WorkKey {
			w.endpoints[i] = e
			return
		}
	}
	w.endpoints = append(w.endpoints, e)
}

func (w *World) RemoveEndpoint(infraID, nodeID, workKey string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.endpoints[:0]
	for _, e := range w.endpoints {
		if !(e.InfraID == infraID && e.NodeID == nodeID && e.WorkKey == workKey) {
			out = append(out, e)
		}
	}
	w.endpoints = out
}

// RuntimePort returns the serving port of a runtime from the catalog.
func (w *World) RuntimePort(id string) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, r := range w.runtimes {
		if r.ID == id {
			return r.Port
		}
	}
	return 0
}

// AppPorts returns the ports of the latest (or given) version of an app.
func (w *World) AppPorts(name string, version int) ([]int, int, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, a := range w.apps {
		if a.Name != name || len(a.Versions) == 0 {
			continue
		}
		v := a.Versions[len(a.Versions)-1]
		for _, av := range a.Versions {
			if av.Version == version {
				v = av
			}
		}
		return v.Ports, v.Version, true
	}
	return nil, 0, false
}

// SpecFor returns any known spec for the given provider, used when a new
// mock node is created from a spec ID the fixtures do not hold.
func (w *World) SpecFor(id string) (tumblebug.Spec, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	s, ok := w.specs[id]
	return s, ok
}

// Providers lists the CSPs that have a verified connection.
func (w *World) Providers() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, c := range w.connConfigs {
		p := strings.ToLower(c.ProviderName)
		if c.Verified && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// RemoveNode drops a node (a deleted VM).
func (w *World) RemoveNode(infraID, nodeID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.nodes[:0]
	for _, n := range w.nodes {
		if !(n.InfraID == infraID && n.ID == nodeID) {
			out = append(out, n)
		}
	}
	w.nodes = out
}
