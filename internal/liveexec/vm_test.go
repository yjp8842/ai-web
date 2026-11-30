package liveexec

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
)

const awsSpec = "aws+us-east-1+g6.2xlarge"

// tries lists each node group request as "name spec zone".
func tries(tb *fakeTB) []string {
	var out []string
	for _, r := range tb.added {
		p := strings.Split(r.SpecID, "+")
		out = append(out, r.Name+" "+p[len(p)-1]+" "+r.Zone)
	}
	return out
}

func createVMOnly(t *testing.T, e *Executor) (portal.Task, *portal.Task) {
	t.Helper()
	r := createReq("", "")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	return taskOf(task), task
}

func TestCreateTriesAnotherZone(t *testing.T) {
	e, tb, _ := newExec()
	tb.fail[awsSpec+"@us-east-1a"] = tumblebug.FailureZoneCapacity
	got, task := createVMOnly(t, e)
	if got.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %s", got.Status, got.Error)
	}
	want := []string{"svc-a g6.2xlarge ", "svc-a-r2 g6.2xlarge us-east-1b"}
	if g := tries(tb); !slices.Equal(g, want) {
		t.Fatalf("tries %v, want %v", g, want)
	}
	for _, r := range tb.added {
		if r.Label[portal.LabelServiceName] != "svc-a" || r.Label["managed-by"] != portal.ManagedByPortal {
			t.Errorf("every try keeps the entered name: %+v", r.Label)
		}
	}
	if !slices.Contains(tb.controls, "svc-a-1:delete-failed") || tb.nodes["svc-a-1"] != nil {
		t.Errorf("the failed try's record should be removed: %v", tb.controls)
	}
	if !slices.Contains(tb.controls, "sg:gpu-vm-svc-a:delete") || slices.Contains(tb.controls, "sg:gpu-vm-svc-a-r2:delete") {
		t.Errorf("the failed try's security group goes, the made node's stays: %v", tb.controls)
	}
	if got.ServiceID != "gpu-vm~svc-a-r2-1" {
		t.Errorf("service id should follow the node that was made: %s", got.ServiceID)
	}
	d := snapshot(task)[portal.LayerVM].Detail
	if !strings.Contains(d, "us-east-1b") || !strings.Contains(d, "us-east-1a: 재고 없음") {
		t.Errorf("VM step should say where it was made and what failed before: %q", d)
	}
}

func TestCreateZonesThenFallbackSpec(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	for _, z := range []string{"a", "b", "c"} {
		tb.fail[awsSpec+"@us-east-1"+z] = tumblebug.FailureZoneCapacity
	}
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %s", got.Status, got.Error)
	}
	want := []string{"svc-a g6.2xlarge ", "svc-a-r2 g6.2xlarge us-east-1b", "svc-a-r3 g6.2xlarge us-east-1c", "svc-a-r4 g6.4xlarge "}
	if g := tries(tb); !slices.Equal(g, want) {
		t.Fatalf("tries %v, want %v", g, want)
	}
	if img := tb.added[3].ImageID; img != DefaultImages[awsSpec] {
		t.Errorf("an AWS fallback in the same region takes the same AMI, got %q", img)
	}
}

func TestCreateRegionStockOutGoesToNextSpec(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	tb.fail[awsSpec] = tumblebug.FailureRegionCapacity
	tb.specs["aws+us-east-1+g6.4xlarge"] = tumblebug.Spec{ID: "aws+us-east-1+g6.4xlarge", AvailabilityStatus: "QuotaExceeded"}
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %s", got.Status, got.Error)
	}
	// A regional stock-out skips the other zones; the fallback without quota is skipped.
	want := []string{"svc-a g6.2xlarge ", "svc-a-r2 g6.xlarge "}
	if g := tries(tb); !slices.Equal(g, want) {
		t.Fatalf("tries %v, want %v", g, want)
	}
}

func TestCreateSoldOutSpecIsNotTried(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	tb.specs[awsSpec] = tumblebug.Spec{ID: awsSpec, AvailabilityStatus: "SoldOut"}
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskSucceeded || len(tb.added) != 1 || tb.added[0].SpecID != "aws+us-east-1+g6.4xlarge" || tb.added[0].Name != "svc-a" {
		t.Fatalf("a spec sold out before the try goes straight to the fallback: %v %s", tries(tb), got.Error)
	}
}

func TestCreateStopsOnQuota(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	tb.fail[awsSpec] = tumblebug.FailureAccountQuota
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskFailed || len(tb.added) != 1 || !strings.Contains(got.Error, "AccountQuota") {
		t.Fatalf("a quota failure must stop at the chosen spec: %v %q", tries(tb), got.Error)
	}
	if tb.nodes["svc-a-1"] != nil {
		t.Error("the failed node's record should be removed")
	}
	if got.ServiceID != "svc-a~svc-a" {
		t.Errorf("no node is left, so the task points at the name again: %s", got.ServiceID)
	}
}

func TestCreateGivesUpWhenEverythingIsOut(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	for _, s := range append([]string{awsSpec}, DefaultFallbacks[awsSpec]...) {
		tb.fail[s] = tumblebug.FailureRegionCapacity
	}
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskFailed || len(tb.added) != 4 || !strings.Contains(got.Error, "재고가 있는 후보를 찾지 못했습니다") ||
		!strings.Contains(got.Error, "g5.2xlarge (us-east-1)") {
		t.Fatalf("all four specs tried, then a clear failure: %v %q", tries(tb), got.Error)
	}
	if len(tb.nodes) != 0 {
		t.Errorf("no failed record should stay: %v", tb.nodes)
	}
}

func TestFallbackImages(t *testing.T) {
	gcp := "gcp+us-central1+g2-standard-8"
	images := WithFallbackImages(DefaultImages, DefaultFallbacks)
	for _, fb := range DefaultFallbacks[gcp] {
		if images[fb] != DefaultImages[gcp] {
			t.Errorf("a GCP image is global, %s should take it: %q", fb, images[fb])
		}
	}
	e := &Executor{Images: DefaultImages}
	if img := e.imageFor(awsSpec, "aws+us-west-2+g6.2xlarge"); img != "" {
		t.Errorf("an AMI is regional, another region must not take it: %q", img)
	}
	if len(DefaultImages) != 3 {
		t.Error("WithFallbackImages must not change the map it is given")
	}
}

func TestDeleteFailedService(t *testing.T) {
	e, tb, _ := newExec()
	tb.nodes["svc-b-1"] = &tumblebug.Node{ID: "svc-b-1", InfraID: "gpu-vm", NodeGroupID: "svc-b", Status: "Failed"}
	svc := portal.Service{ID: "gpu-vm~svc-b-1", InfraID: "gpu-vm", NodeID: "svc-b-1", Layers: []portal.Layer{{Key: portal.LayerVM}}}
	task := portal.NewTaskStore().New(svc.ID, "delete", portal.DeleteSteps(svc))
	e.DeleteService(context.Background(), nil, svc, task)
	if got := taskOf(task); got.Status != portal.TaskSucceeded || !slices.Equal(tb.controls, []string{"svc-b-1:delete-failed", "sg:gpu-vm-svc-b:delete"}) {
		t.Fatalf("a failed node has no VM to terminate, only its record: %+v %v", got, tb.controls)
	}
}

// A retry name another service already has is passed over, and that
// service's failed node is left alone.
func TestRetryNameSkipsAnotherService(t *testing.T) {
	e, tb, _ := newExec()
	tb.nodes["svc-a-r2-1"] = &tumblebug.Node{ID: "svc-a-r2-1", InfraID: "gpu-vm", NodeGroupID: "svc-a-r2", Status: "Failed",
		Label: map[string]string{"managed-by": portal.ManagedByPortal, portal.LabelServiceName: "svc-a-r2"}}
	tb.fail[awsSpec+"@us-east-1a"] = tumblebug.FailureZoneCapacity
	tb.fail[awsSpec+"@us-east-1b"] = tumblebug.FailureZoneCapacity
	got, _ := createVMOnly(t, e)
	if got.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %s", got.Status, got.Error)
	}
	// r3 is removed after its failure, yet not sent again: its security group stays.
	if g := tries(tb); !slices.Equal(g, []string{"svc-a g6.2xlarge ", "svc-a-r3 g6.2xlarge us-east-1b", "svc-a-r4 g6.2xlarge us-east-1c"}) {
		t.Fatalf("tries %v", g)
	}
	if tb.nodes["svc-a-r2-1"] == nil {
		t.Error("another service's failed node must stay")
	}
}

// GCP goes by region in the ETRI CLI's order, us-west4 before the chosen
// us-central1. On 11/30 us-central1-a was out of L4: once us-west4 is out
// too, us-central1 is tried, and its other zone after a. (CB-Tumblebug named
// that failed node <group>-2; findNode goes by the node group, not the suffix.)
func TestGCPOrderLikeTheCLI(t *testing.T) {
	gcp := "gcp+us-central1+g2-standard-8"
	run := func(fail map[string]string) ([]string, portal.Task) {
		e, tb, _ := newExec()
		e.Fallbacks = DefaultFallbacks
		maps.Copy(tb.fail, fail)
		r := createReq("langflow", "pw-secret-1")
		r.Name, r.SpecID = "ai-svc-gcp-01", gcp
		task := newTask(r)
		e.CreateService(context.Background(), nil, r, task)
		var out []string
		for _, a := range tb.added {
			out = append(out, a.Name+" "+strings.Split(a.SpecID, "+")[1]+" "+a.Zone)
			if a.ImageID != DefaultImages[gcp] {
				t.Errorf("%s: a GCP image is global, every region takes it: %q", a.SpecID, a.ImageID)
			}
		}
		return out, taskOf(task)
	}
	if got, task := run(nil); !slices.Equal(got, []string{"ai-svc-gcp-01 us-west4 "}) || task.Status != portal.TaskSucceeded {
		t.Fatalf("us-west4 is tried first: %v %s", got, task.Error)
	}
	got, task := run(map[string]string{
		"gcp+us-west4+g2-standard-8": tumblebug.FailureRegionCapacity,
		gcp + "@us-central1-a":       tumblebug.FailureZoneCapacity,
	})
	want := []string{"ai-svc-gcp-01 us-west4 ", "ai-svc-gcp-01-r2 us-central1 ", "ai-svc-gcp-01-r3 us-central1 us-central1-b"}
	if !slices.Equal(got, want) || task.Status != portal.TaskSucceeded {
		t.Fatalf("tries %v, want %v (%s)", got, want, task.Error)
	}
}

// Out of L4 everywhere, as on 11/30: the limit lets the whole CLI list run,
// northamerica-northeast2 included, and every try's security group goes.
func TestGCPWholeListFitsTheLimit(t *testing.T) {
	e, tb, _ := newExec()
	e.Fallbacks = DefaultFallbacks
	gcp := "gcp+us-central1+g2-standard-8"
	for _, s := range DefaultFallbacks[gcp] {
		region := strings.Split(s, "+")[1]
		for _, z := range []string{"a", "b", "c"} {
			tb.fail[s+"@"+region+"-"+z] = tumblebug.FailureZoneCapacity
		}
	}
	r := createReq("", "")
	r.Name, r.SpecID = "ai-svc-gcp-01", gcp
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	got := taskOf(task)
	if got.Status != portal.TaskFailed || len(tb.added) != 15 || !strings.Contains(got.Error, "재고가 있는 후보를 찾지 못했습니다") {
		t.Fatalf("five regions x three zones, then a clear failure: %d tries, %q", len(tb.added), got.Error)
	}
	if last := tb.added[14]; !strings.Contains(last.SpecID, "northamerica-northeast2") {
		t.Errorf("the last region of the list should be tried: %s", last.SpecID)
	}
	sgs := 0
	for _, c := range tb.controls {
		if strings.HasPrefix(c, "sg:") {
			sgs++
		}
	}
	if sgs != 15 || len(tb.nodes) != 0 {
		t.Errorf("every try's record and security group should go: %d groups, %d nodes left", sgs, len(tb.nodes))
	}
}
