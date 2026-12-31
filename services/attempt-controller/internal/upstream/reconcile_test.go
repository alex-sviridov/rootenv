package upstream

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// stubWriter records calls to PatchAttempt.
type stubWriter struct {
	id    string
	patch map[string]any
}

func (s *stubWriter) PatchAttempt(_ context.Context, id string, patch map[string]any) error {
	s.id = id
	s.patch = patch
	return nil
}

func mustUnstructured(obj map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: obj}
}

func TestPhaseMapping(t *testing.T) {
	cases := []struct {
		phase string
		want  string
	}{
		{"Pending", "provisioning"},
		{"Degraded", "provisioning"},
		{"Ready", "provisioned"},
		{"Failed", "failed"},
		{"Terminating", "decommissioned"},
	}
	for _, tc := range cases {
		if got := phaseToState(tc.phase); got != tc.want {
			t.Errorf("phaseToState(%q) = %q, want %q", tc.phase, got, tc.want)
		}
	}
}

func TestAssetPhaseMapping(t *testing.T) {
	cases := []struct {
		phase string
		want  string
	}{
		{"Running", "provisioned"},
		{"Succeeded", "failed"},
		{"Failed", "failed"},
		{"Pending", "provisioning"},
		{"Terminating", "decommissioned"},
		{"Unknown", "pending"},
		{"", "pending"},
	}
	for _, tc := range cases {
		if got := assetPhaseToState(tc.phase); got != tc.want {
			t.Errorf("assetPhaseToState(%q) = %q, want %q", tc.phase, got, tc.want)
		}
	}
}

func TestAssetPhaseStatusMapping(t *testing.T) {
	cases := []struct {
		phase string
		want  string
	}{
		{"Running", "poweredon"},
		{"Pending", "poweredoff"},
		{"Succeeded", "poweredoff"},
		{"Terminating", "poweredoff"},
		{"", "poweredoff"},
	}
	for _, tc := range cases {
		if got := assetPhaseToStatus(tc.phase); got != tc.want {
			t.Errorf("assetPhaseToStatus(%q) = %q, want %q", tc.phase, got, tc.want)
		}
	}
}

func TestReconcileLabEnvAssetNotRunning(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase": "Ready",
			"assets": []any{
				map[string]any{
					"name":      "workstation",
					"phase":     "Pending",
					"protocols": []any{"ssh"},
				},
			},
		},
	})

	r.ReconcileLabEnv(context.Background(), obj)

	var assets []map[string]any
	b, _ := json.Marshal(w.patch["assets"])
	_ = json.Unmarshal(b, &assets)
	if len(assets) != 1 {
		t.Fatalf("len(assets) = %d", len(assets))
	}
	if assets[0]["state"] != "provisioning" {
		t.Errorf("assets[0].state = %v, want provisioning", assets[0]["state"])
	}
	if assets[0]["status"] != "poweredoff" {
		t.Errorf("assets[0].status = %v, want poweredoff", assets[0]["status"])
	}
}

func TestReconcileLabEnvReady(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	expiresAt := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)
	obj := mustUnstructured(map[string]any{
		"apiVersion": "lab.rootenv.io/v1alpha1",
		"kind":       "LabEnvironment",
		"metadata": map[string]any{
			"name":            "abc123",
			"resourceVersion": "42",
		},
		"status": map[string]any{
			"phase":     "Ready",
			"expiresAt": expiresAt.Format(time.RFC3339),
			"assets": []any{
				map[string]any{
					"name":      "workstation",
					"phase":     "Running",
					"ready":     true,
					"protocols": []any{"ssh"},
				},
			},
		},
	})

	r.ReconcileLabEnv(context.Background(), obj)

	if w.id != "abc123" {
		t.Fatalf("id = %q, want abc123", w.id)
	}
	if w.patch["current_state"] != "provisioned" {
		t.Errorf("current_state = %v", w.patch["current_state"])
	}
	// expires_at should be present on first reconcile
	if _, ok := w.patch["expires_at"]; !ok {
		t.Error("expires_at missing from first patch")
	}
	// assets should be serialised JSON
	assetsJSON, ok := w.patch["assets"]
	if !ok {
		t.Fatal("assets missing from patch")
	}
	var assets []map[string]any
	b, _ := json.Marshal(assetsJSON)
	_ = json.Unmarshal(b, &assets)
	if len(assets) != 1 {
		t.Fatalf("len(assets) = %d", len(assets))
	}
	if assets[0]["name"] != "workstation" {
		t.Errorf("assets[0].name = %v", assets[0]["name"])
	}
	if assets[0]["state"] != "provisioned" {
		t.Errorf("assets[0].state = %v", assets[0]["state"])
	}
	if assets[0]["status"] != "poweredon" {
		t.Errorf("assets[0].status = %v", assets[0]["status"])
	}
	protos, _ := assets[0]["protocols"].([]any)
	if len(protos) != 1 || protos[0] != "ssh" {
		t.Errorf("assets[0].protocols = %v", assets[0]["protocols"])
	}
}

func TestReconcileLabEnvSkipsDuplicateResourceVersion(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{
			"name":            "abc123",
			"resourceVersion": "42",
		},
		"status": map[string]any{"phase": "Ready"},
	})

	r.ReconcileLabEnv(context.Background(), obj)
	w.id = "" // reset
	w.patch = nil

	r.ReconcileLabEnv(context.Background(), obj) // same resourceVersion
	if w.id != "" {
		t.Error("expected second call to be skipped, but PatchAttempt was called")
	}
}

func TestReconcileLabEnvSkipsExpiresAtAfterFirstWrite(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase":     "Ready",
			"expiresAt": "2026-06-16T12:00:00Z",
			"assets":    []any{},
		},
	})
	r.ReconcileLabEnv(context.Background(), obj)
	if _, ok := w.patch["expires_at"]; !ok {
		t.Fatal("expires_at missing on first write")
	}

	// second reconcile with new resourceVersion
	obj.SetResourceVersion("2")
	w.patch = nil
	r.ReconcileLabEnv(context.Background(), obj)
	if _, ok := w.patch["expires_at"]; ok {
		t.Error("expires_at should not be written a second time")
	}
}

func TestReconcileDeleteSetsDecommissioned(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "5"},
	})

	r.ReconcileDelete(context.Background(), obj)

	if w.id != "abc123" {
		t.Fatalf("id = %q, want abc123", w.id)
	}
	if w.patch["current_state"] != "decommissioned" {
		t.Errorf("current_state = %v", w.patch["current_state"])
	}
	if w.patch["desired_state"] != "decommissioned" {
		t.Errorf("desired_state = %v", w.patch["desired_state"])
	}
}

func TestFinalCheckIsCopied(t *testing.T) {
	result := map[string]any{"state": "finished", "checks": []any{map[string]any{"id": "1", "state": "passed"}}}
	for name, tc := range map[string]struct {
		status map[string]any
		want   any
	}{
		"with a result":    {map[string]any{"phase": "Ready", "finalCheck": result}, result},
		"without a result": {map[string]any{"phase": "Ready"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := &stubWriter{}
			r := NewReconciler(w)
			obj := mustUnstructured(map[string]any{
				"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
				"status":   tc.status,
			})
			for event, reconcile := range map[string]func(context.Context, *unstructured.Unstructured){
				"update": r.ReconcileLabEnv, "delete": r.ReconcileDelete,
			} {
				w.patch = nil
				reconcile(context.Background(), obj)
				got, ok := w.patch["final_check"]
				if ok != (tc.want != nil) || !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s: final_check = %v, want %v", event, got, tc.want)
				}
			}
		})
	}
}

func TestReconcileLabEnvEmptyPhaseSkips(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status":   map[string]any{"phase": ""},
	})
	r.ReconcileLabEnv(context.Background(), obj)
	if w.id != "" {
		t.Error("expected empty phase to skip PATCH, but PatchAttempt was called")
	}
}

func TestReconcileLabEnvNoAssets(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status":   map[string]any{"phase": "Pending"},
	})
	r.ReconcileLabEnv(context.Background(), obj)

	if w.patch["current_state"] != "provisioning" {
		t.Errorf("current_state = %v, want provisioning", w.patch["current_state"])
	}
	assets, _ := w.patch["assets"].([]map[string]any)
	if len(assets) != 0 {
		t.Errorf("expected empty assets, got %v", assets)
	}
}

func TestReconcileLabEnvInvalidExpiresAtDoesNotCrash(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase":     "Ready",
			"expiresAt": "not-a-date",
			"assets":    []any{},
		},
	})
	r.ReconcileLabEnv(context.Background(), obj)

	if w.id != "abc123" {
		t.Fatalf("patch not called, id = %q", w.id)
	}
	if _, ok := w.patch["expires_at"]; ok {
		t.Error("expires_at should not be set when expiresAt is invalid")
	}
}

func TestReconcileDeleteClearsExpiresAtCache(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	// Reconcile once to populate caches.
	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase":     "Ready",
			"expiresAt": "2026-06-16T12:00:00Z",
			"assets":    []any{},
		},
	})
	r.ReconcileLabEnv(context.Background(), obj)

	r.ReconcileDelete(context.Background(), obj)

	// After delete, a new reconcile for the same ID should write expires_at again.
	obj.SetResourceVersion("2")
	w.patch = nil
	r.ReconcileLabEnv(context.Background(), obj)

	if _, ok := w.patch["expires_at"]; !ok {
		t.Error("expires_at should be written again after delete cleared the cache")
	}
}

func TestReconcileLabEnvMultipleAssets(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase": "Ready",
			"assets": []any{
				map[string]any{"name": "server-0", "phase": "Running", "protocols": []any{"ssh"}},
				map[string]any{"name": "server-1", "phase": "Pending", "protocols": []any{}},
			},
		},
	})
	r.ReconcileLabEnv(context.Background(), obj)

	var assets []map[string]any
	b, _ := json.Marshal(w.patch["assets"])
	_ = json.Unmarshal(b, &assets)
	if len(assets) != 2 {
		t.Fatalf("len(assets) = %d", len(assets))
	}
	if assets[0]["state"] != "provisioned" {
		t.Errorf("server-0 state = %v", assets[0]["state"])
	}
	if assets[1]["state"] != "provisioning" {
		t.Errorf("server-1 state = %v", assets[1]["state"])
	}
}

func TestReconcileLabEnvSetsExpiresAtFromMetav1Time(t *testing.T) {
	w := &stubWriter{}
	r := NewReconciler(w)

	ts := metav1.NewTime(time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC))
	obj := mustUnstructured(map[string]any{
		"metadata": map[string]any{"name": "abc123", "resourceVersion": "1"},
		"status": map[string]any{
			"phase":     "Ready",
			"expiresAt": ts.UTC().Format(time.RFC3339),
			"assets":    []any{},
		},
	})
	r.ReconcileLabEnv(context.Background(), obj)
	if w.patch["expires_at"] != "2026-06-16 12:00:00.000Z" {
		t.Errorf("expires_at = %v", w.patch["expires_at"])
	}
}
