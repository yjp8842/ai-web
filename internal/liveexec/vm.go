package liveexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

// DefaultFallbacks follow the VM creation of ETRI's CLI: out of stock, the
// other zones of the region, then these specs in order. AWS tries the
// chosen g6.2xlarge first, then the same L4 (g6.4xlarge, g6.xlarge), then
// A10G (g5.2xlarge), all in us-east-1. GCP keeps g2-standard-8 and goes by
// region in the CLI's order, us-west4 first: a list that names the chosen
// spec itself puts it at that place instead of first. Every one has 24 GB of
// GPU memory, so the model fit judged for the chosen spec still holds.
var DefaultFallbacks = map[string][]string{
	"aws+us-east-1+g6.2xlarge": {
		"aws+us-east-1+g6.4xlarge", "aws+us-east-1+g6.xlarge", "aws+us-east-1+g5.2xlarge",
	},
	"gcp+us-central1+g2-standard-8": {
		"gcp+us-west4+g2-standard-8", "gcp+us-central1+g2-standard-8", "gcp+us-east1+g2-standard-8",
		"gcp+us-west1+g2-standard-8", "gcp+northamerica-northeast2+g2-standard-8",
	},
}

// candidates is the order a creation tries the specs in: the chosen spec
// first, then its fallbacks, unless the fallback list names the chosen spec,
// which then takes that place.
func (e *Executor) candidates(chosen string) []string {
	list := e.Fallbacks[chosen]
	if slices.Contains(list, chosen) {
		return list
	}
	return append([]string{chosen}, list...)
}

// MaxVMAttempts bounds the node groups one service creation may try. It is
// enough for the whole ETRI CLI list: GCP's five regions with three or four
// zones each, or AWS's four specs over the zones of us-east-1.
const MaxVMAttempts = 24

// LoadFallbacks returns DefaultFallbacks with the entries of an optional JSON
// file {specId: [fallbackSpecId, ...]}; an empty list removes the spec's
// fallbacks, and naming the spec itself in its list sets where it is tried.
func LoadFallbacks(path string) (map[string][]string, error) {
	out := maps.Clone(DefaultFallbacks)
	if path == "" {
		return out, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var extra map[string][]string
	if err := json.Unmarshal(b, &extra); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for k, v := range extra {
		if len(v) == 0 {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out, nil
}

// WithFallbackImages returns images plus an entry for every fallback spec
// that has none, taken from the spec it stands in for when one image serves
// both (imageFor). A node made on a fallback then lists its spec, and that
// spec can be chosen again.
func WithFallbackImages(images map[string]string, fallbacks map[string][]string) map[string]string {
	out := maps.Clone(images)
	e := &Executor{Images: images}
	for chosen, list := range fallbacks {
		for _, spec := range list {
			if out[spec] == "" {
				if img := e.imageFor(chosen, spec); img != "" {
					out[spec] = img
				}
			}
		}
	}
	return out
}

// imageFor is the image a candidate spec gets: its own, or the chosen spec's
// when one image serves both. That is the same CSP, and for AWS also the
// same region, since an AMI is regional (a GCP image is global).
func (e *Executor) imageFor(chosen, spec string) string {
	if img := e.Images[spec]; img != "" {
		return img
	}
	c, s := strings.Split(chosen, "+"), strings.Split(spec, "+")
	if len(c) != 3 || len(s) != 3 || c[0] != s[0] || (s[0] == "aws" && c[1] != s[1]) {
		return ""
	}
	return e.Images[chosen]
}

// specLabel is "g6.2xlarge (us-east-1)" for aws+us-east-1+g6.2xlarge.
func specLabel(spec string) string {
	if p := strings.Split(spec, "+"); len(p) == 3 {
		return p[2] + " (" + p[1] + ")"
	}
	return spec
}

// vmEnd is how one try ended.
type vmEnd int

const (
	vmCreated  vmEnd = iota
	vmNextZone       // out of stock in that zone: try another zone of the region
	vmNextSpec       // out of stock in the region, or a fallback that cannot be used
	vmStop           // anything else: the task fails here
)

type vmTry struct {
	node      tumblebug.Node
	end       vmEnd
	why       string   // one line for the task: what failed where
	zone      string   // the zone the try went to
	suggested []string // zones the CSP offered instead (AWS only)
}

// createVM creates the service's node. It tries the specs in candidates
// order (the chosen one first unless its fallback list places it), letting
// CB-Tumblebug pick a zone that offers each. Out of stock in that zone, it
// tries the region's other zones; out of stock in the whole region, it moves
// to the next spec, tried the same way.
//
// Only a stock-out moves on from the chosen spec: a quota, a permission or a
// wrong request stops the task, since a different spec would hide it. A
// fallback that cannot be used (no image, not offered, refused) is skipped.
//
// Every try is a node group of its own (name, then name-r2, name-r3, ...):
// CB-Tumblebug keeps a node group's security group and would reuse it in
// the next zone's network, where it does not apply (AI-App docs/api/etri.md).
// A failed try's node record is removed. The service keeps the entered name
// through the portal.LabelServiceName label.
func (e *Executor) createVM(ctx context.Context, r portal.CreateRequest, t *portal.Task) (tumblebug.Node, bool) {
	t.Begin(portal.LayerVM, "")
	fail := func(msg string, misses []string) (tumblebug.Node, bool) {
		if len(misses) > 0 {
			msg += " (앞선 시도: " + strings.Join(misses, " → ") + ")"
		}
		t.Fail(portal.LayerVM, msg)
		return tumblebug.Node{}, false
	}
	var misses []string
	n := 0
	used := map[string]bool{} // node group names this creation has sent
	for _, spec := range e.candidates(r.SpecID) {
		fallback := spec != r.SpecID
		image := e.imageFor(r.SpecID, spec)
		if image == "" {
			if !fallback {
				return fail("이 GPU 스펙의 기본 이미지가 설정되어 있지 않습니다: "+spec, nil)
			}
			misses = append(misses, specLabel(spec)+": 이미지 없음")
			continue
		}
		// CB-Tumblebug's pre-flight check: a sold-out spec is not tried, and a
		// fallback the account cannot use is skipped. The chosen spec is tried
		// unless sold out, so its own refusal says why.
		sp, spErr := e.TB.Spec(ctx, spec)
		switch {
		case spErr == nil && sp.AvailabilityStatus == "SoldOut":
			misses = append(misses, specLabel(spec)+": 재고 없음 (사전 확인)")
			continue
		case fallback && spErr != nil:
			misses = append(misses, specLabel(spec)+": 스펙 정보 없음")
			continue
		case fallback && (sp.AvailabilityStatus == "QuotaExceeded" || sp.AvailabilityStatus == "Unsupported"):
			misses = append(misses, specLabel(spec)+": "+sp.AvailabilityStatus)
			continue
		}
		zones, tried := []string{""}, map[string]bool{}
	zone:
		for z := 0; z < len(zones); z++ {
			if n >= MaxVMAttempts {
				return fail(fmt.Sprintf("VM을 %d번 시도했지만 만들지 못했습니다", n), misses)
			}
			n++
			res := e.tryVM(ctx, t, r, spec, image, zones[z], n, fallback, used)
			switch res.end {
			case vmCreated:
				detail := res.node.CSPSpecName + " · " + placeOf(res.node) + " · " + res.node.PublicIP
				if len(misses) > 0 {
					detail += " (앞선 시도: " + strings.Join(misses, " → ") + ")"
				}
				t.Done(portal.LayerVM, detail)
				return res.node, true
			case vmStop:
				return fail(res.why, misses)
			case vmNextSpec:
				misses = append(misses, res.why)
				break zone
			case vmNextZone:
				misses = append(misses, res.why)
				tried[res.zone] = true
				for _, c := range slices.Concat(res.suggested, sp.AvailableZones) {
					if c != "" && !tried[c] && !slices.Contains(zones, c) {
						zones = append(zones, c)
					}
				}
			}
		}
	}
	return fail("재고가 있는 후보를 찾지 못했습니다", misses)
}

// tryVM is one node group: review, add, wait. A node that failed to be
// created is classified by CB-Tumblebug's failure class, then its record is
// removed so the next try starts clean.
func (e *Executor) tryVM(ctx context.Context, t *portal.Task, r portal.CreateRequest, spec, image, zone string, n int, fallback bool, used map[string]bool) vmTry {
	group := e.freeGroup(ctx, r.Name, n, used)
	used[group] = true
	where := specLabel(spec)
	if zone != "" {
		where += " · " + zone
	}
	attempt := fmt.Sprintf("%s · 시도 %d", where, n)
	skip := vmStop // a fallback that cannot be used is skipped, the chosen spec stops
	if fallback {
		skip = vmNextSpec
	}
	req := tumblebug.NodeGroupReq{
		Name: group, SpecID: spec, ImageID: image, NodeGroupSize: 1, RootDiskSize: e.RootDiskGiB, Zone: zone,
		Description: r.Description, Label: map[string]string{"managed-by": portal.ManagedByPortal, portal.LabelServiceName: r.Name},
	}

	t.Progress(portal.LayerVM, "reviewing", attempt, "")
	rv, err := e.TB.ReviewNodeGroup(ctx, e.NS, e.InfraID, req)
	if err != nil {
		return vmTry{end: vmStop, why: "사전 검토 실패: " + upstream.MessageOf(err)}
	}
	if !rv.CanCreate {
		why := "사전 검토에서 만들 수 없다고 답했습니다: " + reviewReason(rv)
		if fallback {
			why = where + ": 사전 검토 거절 (" + reviewReason(rv) + ")"
		}
		return vmTry{end: skip, why: why}
	}

	t.Progress(portal.LayerVM, "creating", attempt, "")
	addErr := e.TB.AddNodeGroup(ctx, e.NS, e.InfraID, req)
	node, err := e.findNode(ctx, group)
	if err != nil {
		if addErr != nil {
			why := "VM 생성 실패: " + upstream.MessageOf(addErr)
			if fallback {
				why = where + ": " + why
			}
			// No node, but CB-Tumblebug may have made the group's security group.
			return vmTry{end: skip, why: why + e.dropSecurityGroup(ctx, e.InfraID, group)}
		}
		return vmTry{end: vmStop, why: "만든 노드를 찾지 못했습니다: " + upstream.MessageOf(err)}
	}
	t.SetService(portal.ServiceID(node.InfraID, node.ID))
	if addErr == nil {
		node, err = e.waitNode(ctx, node, "Running", true)
		if err == nil {
			return vmTry{node: node, end: vmCreated, zone: node.Region.Zone}
		}
		if node.Status != "Failed" {
			return vmTry{node: node, end: vmStop, why: err.Error()}
		}
	} else if node.Status != "Failed" {
		// Still creating, or a state the failure class does not cover: leave
		// it for a person to look at rather than guess.
		return vmTry{node: node, end: vmStop, why: "VM 생성 실패: " + upstream.MessageOf(addErr)}
	}

	// The node failed. Read it whole for the failure record, then remove it.
	if full, err := e.TB.Node(ctx, e.NS, node.InfraID, node.ID); err == nil {
		full.InfraID = node.InfraID
		node = full
	}
	f := node.Failure
	res := vmTry{zone: firstNonEmpty(zone, node.Region.Zone)}
	if f != nil {
		res.zone, res.suggested = firstNonEmpty(f.AttemptedZone, res.zone), f.SuggestedZones
	}
	place := specLabel(spec)
	if res.zone != "" {
		place += " · " + res.zone
	}
	class := ""
	if f != nil {
		class = f.Class
	}
	switch class {
	case tumblebug.FailureZoneCapacity:
		res.end, res.why = vmNextZone, place+": 재고 없음"
	case tumblebug.FailureRegionCapacity:
		res.end, res.why = vmNextSpec, place+": 리전 재고 없음"
	default:
		msg := firstNonEmpty(node.SystemMessage, upstream.MessageOf(addErr))
		if f != nil && f.Message != "" {
			msg = f.Message
		}
		if class != "" {
			msg = class + ": " + msg
		}
		res.end, res.why = skip, "VM 생성 실패: "+msg
		if fallback {
			res.why = place + ": " + msg
		}
	}
	// Only a record this creation made is removed.
	if node.Label["managed-by"] == portal.ManagedByPortal && node.Label[portal.LabelServiceName] == r.Name {
		t.Progress(portal.LayerVM, "cleaning-failed", node.ID, "")
		if err := e.TB.DeleteFailedNode(ctx, e.NS, node.InfraID, node.ID); err != nil && !errors.Is(err, tumblebug.ErrNotFound) {
			res.why += " (실패한 노드 기록 " + node.ID + "을 지우지 못했습니다: " + upstream.MessageOf(err) + ")"
		} else {
			res.why += e.dropSecurityGroup(ctx, node.InfraID, group)
		}
	}
	t.SetService(portal.ServiceID(r.Name, r.Name))
	return res
}

// dropSecurityGroup removes the security group of a node group that has no
// node left. CB-Tumblebug keeps it after the nodes go, and a later group of
// the same name would reuse it, in another region's network where it does
// not exist (11/30: us-west4). It answers a note for the task when it fails.
func (e *Executor) dropSecurityGroup(ctx context.Context, infra, group string) string {
	if group == "" {
		return ""
	}
	if err := e.TB.DeleteNodeGroupSecurityGroup(ctx, e.NS, infra, group); err != nil && !errors.Is(err, tumblebug.ErrNotFound) {
		return " (보안 그룹 " + infra + "-" + group + "을 지우지 못했습니다: " + upstream.MessageOf(err) + ")"
	}
	return ""
}

// freeGroup is the node group name of try n: the entered name first, then
// name-r<n>. It never repeats a name this creation sent (its security group
// outlives the removed node record), and moves past a name another node
// group has (a service may itself be called name-r2).
func (e *Executor) freeGroup(ctx context.Context, name string, n int, used map[string]bool) string {
	for k := n; k < n+20; k++ {
		g := name
		if k > 1 {
			g = fmt.Sprintf("%s-r%d", name, k)
		}
		if used[g] {
			continue
		}
		if _, err := e.findNode(ctx, g); err != nil {
			return g
		}
	}
	return fmt.Sprintf("%s-r%d", name, n+20)
}

func reviewReason(rv tumblebug.NodeGroupReview) string {
	parts := append([]string{}, rv.Errors...)
	if len(parts) == 0 && rv.Message != "" {
		parts = append(parts, rv.Message)
	}
	if len(parts) == 0 {
		parts = append(parts, rv.Status)
	}
	return strings.Join(parts, "; ")
}

// placeOf is the node's zone, or its region when the zone is not known.
func placeOf(n tumblebug.Node) string {
	return firstNonEmpty(n.Region.Zone, n.Region.Region)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
