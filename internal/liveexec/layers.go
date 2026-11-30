package liveexec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

// AppEnv is the env an application gets to reach the inference service,
// from the AI-App start scripts:
//
//   - dify: VLLM_BASE_URL, an OpenAI compatible server (…/v1)
//   - open-webui: OLLAMA_BASE_URL, Ollama without /v1
//   - langflow: MODEL_BASE_URL (…/v1), MODEL_API_KEY (vLLM key) and
//     LANGFLOW_SUPERUSER_PASSWORD
//
// prev is the env of an earlier deployment, kept for the keys this does not
// set (the Langflow password on a restart); the address is always taken from
// the endpoint now, since a resumed VM can have a new IP.
func AppEnv(app, runtime string, ep aiapp.Endpoint, secret string, prev map[string]string) map[string]string {
	env := map[string]string{}
	for k, v := range prev {
		env[k] = v
	}
	openai := strings.TrimRight(ep.URL, "/")
	if !strings.HasSuffix(openai, "/v1") {
		openai += "/v1"
	}
	switch app {
	case "dify":
		env["VLLM_BASE_URL"] = openai
	case "open-webui":
		env["OLLAMA_BASE_URL"] = strings.TrimSuffix(openai, "/v1")
	case "langflow":
		env["MODEL_BASE_URL"] = openai
		if ep.APIKey != "" && runtime == "vllm" {
			env["MODEL_API_KEY"] = ep.APIKey
		}
		if secret != "" {
			env["LANGFLOW_SUPERUSER_PASSWORD"] = secret
		}
	}
	if len(env) == 0 {
		return nil
	}
	return env
}

// LayerAction runs the steps the portal prepared, in their order (start
// bottom-up, stop the application first; the portal checked the rules).
func (e *Executor) LayerAction(ctx context.Context, _ *portal.Portal, svc portal.Service, _ string, action string, t *portal.Task) {
	target := aiapp.Target{Kind: "node", NsID: e.NS, InfraID: svc.InfraID, NodeID: svc.NodeID}
	for _, s := range t.StepsSnapshot() {
		t.Begin(s.Key, "")
		var ok bool
		switch s.Key {
		case portal.LayerVM:
			ok = e.vmAction(ctx, t, svc, action)
		case portal.LayerInference, portal.LayerApp:
			if action == "stop" {
				ok = e.remove(ctx, t, s.Key, layerDeployment(svc, s.Key))
			} else {
				ok = e.redeploy(ctx, t, s.Key, target, layerDeployment(svc, s.Key))
			}
		}
		if !ok {
			return
		}
		t.Done(s.Key, "")
	}
	t.Succeed()
}

func layerDeployment(svc portal.Service, key string) string {
	for _, l := range svc.Layers {
		if l.Key == key {
			return l.DeploymentID
		}
	}
	return ""
}

// vmAction resumes or suspends the node (a VM stop is a suspend only).
func (e *Executor) vmAction(ctx context.Context, t *portal.Task, svc portal.Service, action string) bool {
	op, want := "resume", "Running"
	if action == "stop" {
		op, want = "suspend", "Suspended"
	}
	if err := e.TB.ControlNode(ctx, e.NS, svc.InfraID, svc.NodeID, op); err != nil {
		t.Fail(portal.LayerVM, "VM "+op+" 요청 실패: "+upstream.MessageOf(err))
		return false
	}
	t.Progress(portal.LayerVM, strings.ToLower(want), "", "")
	n, err := e.TB.Node(ctx, e.NS, svc.InfraID, svc.NodeID)
	if err != nil {
		t.Fail(portal.LayerVM, "VM 상태를 읽지 못했습니다: "+upstream.MessageOf(err))
		return false
	}
	if n.InfraID == "" {
		n.InfraID = svc.InfraID
	}
	if _, err := e.waitNode(ctx, n, want, action == "start"); err != nil {
		t.Fail(portal.LayerVM, err.Error())
		return false
	}
	return true
}

// remove takes a deployment down and waits until it is gone.
func (e *Executor) remove(ctx context.Context, t *portal.Task, key, id string) bool {
	if id == "" {
		return true // nothing deployed
	}
	if err := e.AI.DeleteDeployment(ctx, id); err != nil {
		t.Fail(key, "내리기 요청 실패: "+upstream.MessageOf(err))
		return false
	}
	return e.waitRemoved(ctx, t, key, id)
}

// redeploy asks AI-API to send the layer's last deployment request again.
// AI-App has no separate start: a stopped layer is brought back by deploying
// the same request (vLLM keeps its API key on the same node). An application
// gets its inference address afresh; AI-API keeps the rest of its env.
func (e *Executor) redeploy(ctx context.Context, t *portal.Task, key string, target aiapp.Target, id string) bool {
	if id == "" {
		t.Fail(key, "이전 배포 기록이 없어 다시 올릴 수 없습니다")
		return false
	}
	var env map[string]string
	if key == portal.LayerApp {
		d, err := e.AI.Deployment(ctx, id)
		if err != nil || d.Request.App == nil {
			t.Fail(key, "이전 응용 배포 기록을 읽지 못했습니다")
			return false
		}
		ep, err := e.inferenceEndpoint(ctx, target)
		if err != nil {
			t.Fail(key, "추론 서비스 주소를 읽지 못했습니다. 추론 서비스가 떠 있어야 합니다: "+upstream.MessageOf(err))
			return false
		}
		if d.Request.App.Name == "langflow" && ep.RuntimeID == "vllm" {
			if k, err := e.AI.APIKey(ctx, e.NS, target.InfraID, target.NodeID); err == nil {
				ep.APIKey = k
			}
		}
		// Only the address keys (and the vLLM key) are sent; AI-API keeps the
		// rest of the env, such as the Langflow password.
		env = AppEnv(d.Request.App.Name, ep.RuntimeID, ep, "", nil)
	}
	dep, err := e.AI.Redeploy(ctx, id, env)
	if err != nil {
		t.Fail(key, "다시 배포 요청 실패: "+upstream.MessageOf(err))
		return false
	}
	t.Progress(key, "pending", "", dep.ID)
	return e.waitDeployment(ctx, t, dep.ID, key, key)
}

// DeleteService takes the service down and removes its VM, in the order of
// portal.DeleteSteps. The portal allowed it only for a VM it made. A step
// that fails stops the deletion there, so nothing is left half-known: what
// is done shows as done, the rest as waiting.
func (e *Executor) DeleteService(ctx context.Context, _ *portal.Portal, svc portal.Service, t *portal.Task) {
	for _, s := range t.StepsSnapshot() {
		t.Begin(s.Key, "")
		var ok bool
		switch s.Key {
		case portal.LayerApp, portal.LayerInference:
			ok = e.remove(ctx, t, s.Key, layerDeployment(svc, s.Key))
		case portal.LayerVM:
			ok = e.deleteVM(ctx, t, svc)
		}
		if !ok {
			return
		}
		t.Done(s.Key, "")
	}
	t.Succeed()
}

// deleteVM terminates the node, waits until CB-Tumblebug reports it
// Terminated (or gone), then deletes the record so it leaves every list. A
// node whose creation failed has no VM to terminate: its record is removed.
// Last, the node group's security group goes too (best effort: one left
// behind is released with Tumblebug's DELETE …/sharedResources).
func (e *Executor) deleteVM(ctx context.Context, t *portal.Task, svc portal.Service) bool {
	n, nerr := e.TB.Node(ctx, e.NS, svc.InfraID, svc.NodeID)
	group := ""
	if nerr == nil {
		group = n.NodeGroupID
	}
	if nerr == nil && n.Status == "Failed" {
		t.Progress(portal.LayerVM, "deleting", "", "")
		if err := e.TB.DeleteFailedNode(ctx, e.NS, svc.InfraID, svc.NodeID); err != nil && !errors.Is(err, tumblebug.ErrNotFound) {
			t.Fail(portal.LayerVM, "생성에 실패한 VM의 기록을 지우지 못했습니다: "+upstream.MessageOf(err))
			return false
		}
		e.dropSecurityGroup(ctx, svc.InfraID, group)
		return true
	}
	err := e.TB.ControlNode(ctx, e.NS, svc.InfraID, svc.NodeID, "terminate")
	if err != nil && !errors.Is(err, tumblebug.ErrNotFound) {
		t.Fail(portal.LayerVM, "VM 종료 요청 실패: "+upstream.MessageOf(err))
		return false
	}
	if err == nil {
		t.Progress(portal.LayerVM, "terminating", "", "")
		if !e.waitGone(ctx, t, svc) {
			return false
		}
	}
	t.Progress(portal.LayerVM, "deleting", "", "")
	if err := e.TB.DeleteNode(ctx, e.NS, svc.InfraID, svc.NodeID); err != nil && !errors.Is(err, tumblebug.ErrNotFound) {
		t.Fail(portal.LayerVM, "VM은 종료했지만 기록을 지우지 못했습니다: "+upstream.MessageOf(err))
		return false
	}
	e.dropSecurityGroup(ctx, svc.InfraID, group)
	return true
}

// waitGone polls until the node is Terminated or no longer listed.
func (e *Executor) waitGone(ctx context.Context, t *portal.Task, svc portal.Service) bool {
	deadline := time.Now().Add(e.vmWait())
	for {
		n, err := e.TB.Node(ctx, e.NS, svc.InfraID, svc.NodeID)
		if errors.Is(err, tumblebug.ErrNotFound) || (err == nil && n.Status == "Terminated") {
			return true
		}
		if err == nil && n.Status == "Failed" {
			t.Fail(portal.LayerVM, "VM 종료가 Failed 상태로 끝났습니다")
			return false
		}
		if time.Now().After(deadline) {
			t.Fail(portal.LayerVM, fmt.Sprintf("VM이 %s 안에 종료되지 않았습니다", e.vmWait()))
			return false
		}
		if !sleep(ctx, e.tbPoll()) {
			t.Fail(portal.LayerVM, "중단됨")
			return false
		}
	}
}
