// pipeline_inventory_test.go: pins the reconciling-stage inventory collection
// (D48, task 4.4/4.5). The pipeline MUST collect AFTER RecordStack created the
// stacks row and BEFORE merge-and-push, persist via the inventory recorder,
// and treat ANY collection failure as best-effort: server-visible event row
// (NULL from/to — not a fake state transition) while the request still ends
// succeeded. Success adds NO extra event.
package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/terramate"
)

// fakeInventoryCollector records CollectInventory calls and returns the
// configured inventory / error.
type fakeInventoryCollector struct {
	mu       sync.Mutex
	calls    int
	lastDir  string
	lastPctx *terramate.PlanCtx
	inv      *terramate.StackInventory
	err      error
	order    *[]string // shared call-order trace
}

func (f *fakeInventoryCollector) CollectInventory(_ context.Context, dir string, pctx *terramate.PlanCtx) (*terramate.StackInventory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastDir = dir
	f.lastPctx = pctx
	if f.order != nil {
		*f.order = append(*f.order, "collect")
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.inv == nil {
		f.inv = &terramate.StackInventory{
			Outputs: []terramate.StackOutput{
				{Name: "vpc_id", Value: "vpc-1"},
				{Name: "db_password", Value: "", Sensitive: true},
			},
			Resources: []terramate.StackResource{
				{Type: "alicloud_vpc", Name: "main", Attributes: map[string]string{"id": "vpc-1"}},
			},
		}
	}
	return f.inv, nil
}

// fakeStackInventoryRecorder records RecordStackInventory calls.
type fakeStackInventoryRecorder struct {
	mu            sync.Mutex
	calls         int
	lastReqID     int64
	lastOutputs   []byte
	lastResources []byte
	err           error
	order         *[]string // shared call-order trace
}

func (f *fakeStackInventoryRecorder) RecordStackInventory(_ context.Context, req Request, outputsJSON, resourcesJSON []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastReqID = req.ID
	f.lastOutputs = outputsJSON
	f.lastResources = resourcesJSON
	if f.order != nil {
		*f.order = append(*f.order, "record_inventory")
	}
	return f.err
}

// fakeStackRecorder implements StackRecorder and appends to a shared order
// slice so tests can pin the record -> collect -> persist sequence.
type fakeStackRecorder struct {
	mu    sync.Mutex
	calls int
	order *[]string
}

func (f *fakeStackRecorder) RecordStack(_ context.Context, _ Request) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	*f.order = append(*f.order, "record_stack")
	return nil
}

// failingWorkspace overrides CheckoutCommit to fail (dir-resolution path).
type failingWorkspace struct {
	*fakeWorkspaceManager
}

func (f *failingWorkspace) CheckoutCommit(_ context.Context, _ int64, _ string) (string, error) {
	return "", errors.New("checkout boom")
}

// newInventoryTestPipeline assembles a reconciling-stage pipeline with the
// inventory collaborators wired via SetInventoryCollector (the production
// wiring shape) plus a StackRecorder and a shared call-order slice.
func newInventoryTestPipeline(t *testing.T) (*Pipeline, *fakeInventoryCollector, *fakeStackInventoryRecorder, *memRequestStore, *MemEventRecorder, *[]string) {
	t.Helper()
	cg := &fakeCodeGenerator{}
	tr := &fakeTerramateRunner{}
	ws := &fakeWorkspaceManager{commitSHA: "deadbeef"}
	store := &memRequestStore{req: Request{ID: 1, Status: StatusReconciling, Version: 1}}
	rec := &MemEventRecorder{}
	order := &[]string{}
	col := &fakeInventoryCollector{order: order}
	recd := &fakeStackInventoryRecorder{order: order}
	p := NewPipeline(cg, tr, ws, store, NewEventLogger(rec), nil, nil, nil, nil, &fakeStackRecorder{order: order}, nil)
	p.SetInventoryCollector(col, recd)
	return p, col, recd, store, rec, order
}

// findEvent returns the first recorded event whose message contains substr.
func findEvent(rec *MemEventRecorder, substr string) *RecordedEvent {
	for i := range rec.Events {
		if strings.Contains(rec.Events[i].Message, substr) {
			return &rec.Events[i]
		}
	}
	return nil
}

func pinnedRequest() Request {
	pin := "deadbeef"
	return Request{ID: 1, Status: StatusReconciling, Version: 1, PinnedCommit: &pin}
}

// TestPipeline_ReconcilingCollectsInventory: happy path — collection runs in
// the apply-stage workdir, after RecordStack and before persist; the request
// still ends succeeded with exactly ONE event (reconcile_done — no success
// event for inventory).
func TestPipeline_ReconcilingCollectsInventory(t *testing.T) {
	p, col, recd, store, rec, order := newInventoryTestPipeline(t)
	store.req = pinnedRequest()

	if err := p.Execute(context.Background(), 1); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	assert.Equal(t, StatusSucceeded, store.req.Status)
	assert.Equal(t, 1, col.calls, "collector called exactly once")
	assert.Equal(t, "/tmp/fake-workdir", col.lastDir, "collection runs in the checkout dir")
	require.Equal(t, 1, recd.calls, "recorder called exactly once")
	assert.Equal(t, int64(1), recd.lastReqID)

	var gotOutputs []terramate.StackOutput
	require.NoError(t, json.Unmarshal(recd.lastOutputs, &gotOutputs))
	assert.Equal(t, col.inv.Outputs, gotOutputs, "outputs persisted in the pinned JSON shape")

	var gotResources []terramate.StackResource
	require.NoError(t, json.Unmarshal(recd.lastResources, &gotResources))
	assert.Equal(t, col.inv.Resources, gotResources, "resources persisted in the pinned JSON shape")

	require.Equal(t, []string{"record_stack", "collect", "record_inventory"}, *order,
		"inventory MUST be collected after RecordStack creates the row")

	assert.Equal(t, 1, rec.Count(), "success adds no event beyond reconcile_done")
	last := rec.Last()
	require.NotNil(t, last)
	require.NotNil(t, last.ToStatus)
	assert.Equal(t, StatusSucceeded, *last.ToStatus)
}

// TestPipeline_ReconcilingInventoryFailureStillSucceeds: collection failure
// writes one NULL-from/to event and does NOT change the request outcome.
func TestPipeline_ReconcilingInventoryFailureStillSucceeds(t *testing.T) {
	p, col, recd, store, rec, _ := newInventoryTestPipeline(t)
	store.req = pinnedRequest()
	col.err = errors.New("terraform output boom")

	if err := p.Execute(context.Background(), 1); err != nil {
		t.Fatalf("Execute returned error: %v (collection failure must not fail the request)", err)
	}

	assert.Equal(t, StatusSucceeded, store.req.Status)
	assert.Equal(t, 0, recd.calls, "nothing persisted when collection failed")

	require.Equal(t, 2, rec.Count(), "want reconcile_done + inventory failure event")
	last := findEvent(rec, "terraform output boom")
	require.NotNil(t, last, "inventory failure event missing")
	assert.Nil(t, last.FromStatus, "failure event is a log row, not a state transition")
	assert.Nil(t, last.ToStatus)
}

// TestPipeline_ReconcilingPersistFailureStillSucceeds: a recorder failure is
// equally best-effort — event + server log, request still succeeded.
func TestPipeline_ReconcilingPersistFailureStillSucceeds(t *testing.T) {
	p, _, recd, store, rec, _ := newInventoryTestPipeline(t)
	store.req = pinnedRequest()
	recd.err = errors.New("stacks update failed")

	if err := p.Execute(context.Background(), 1); err != nil {
		t.Fatalf("Execute returned error: %v (persist failure must not fail the request)", err)
	}

	assert.Equal(t, StatusSucceeded, store.req.Status)
	require.Equal(t, 2, rec.Count())
	assert.NotNil(t, findEvent(rec, "stacks update failed"), "persist failure event missing")
}

// TestPipeline_ReconcilingDirFailureStillSucceeds: failing to resolve the
// apply-stage directory skips collection entirely (collector untouched) and
// only logs the event.
func TestPipeline_ReconcilingDirFailureStillSucceeds(t *testing.T) {
	cg := &fakeCodeGenerator{}
	tr := &fakeTerramateRunner{}
	ws := &failingWorkspace{&fakeWorkspaceManager{commitSHA: "deadbeef"}}
	store := &memRequestStore{req: pinnedRequest()}
	rec := &MemEventRecorder{}
	col := &fakeInventoryCollector{}
	recd := &fakeStackInventoryRecorder{}
	p := NewPipeline(cg, tr, ws, store, NewEventLogger(rec), nil, nil, nil, nil, nil, nil)
	p.SetInventoryCollector(col, recd)

	if err := p.Execute(context.Background(), 1); err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	assert.Equal(t, StatusSucceeded, store.req.Status)
	assert.Equal(t, 0, col.calls, "collector must not run when the dir cannot be resolved")
	require.Equal(t, 2, rec.Count())
	assert.NotNil(t, findEvent(rec, "checkout boom"), "dir failure event missing")
}
