package downstream

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/alex-sviridov/rootenv/services/attempt-controller/internal/k8s"
)

const testNamespace = "rootenv-labs"

// applyAsCreateOrUpdate makes the fake dynamic client's Server-Side Apply
// behave like a real apiserver: create if absent, overwrite if present.
func applyAsCreateOrUpdate(dyn *fake.FakeDynamicClient) {
	dyn.PrependReactor("patch", "*", func(action clienttesting.Action) (bool, runtime.Object, error) {
		patchAction := action.(clienttesting.PatchAction)
		if patchAction.GetPatchType() != types.ApplyPatchType {
			return false, nil, nil
		}
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON(patchAction.GetPatch()); err != nil {
			return true, nil, err
		}
		obj.SetName(patchAction.GetName())
		obj.SetNamespace(patchAction.GetNamespace())
		gvr := patchAction.GetResource()
		if _, err := dyn.Tracker().Get(gvr, patchAction.GetNamespace(), patchAction.GetName()); err != nil {
			if err := dyn.Tracker().Create(gvr, obj, patchAction.GetNamespace()); err != nil {
				return true, nil, err
			}
			return true, obj, nil
		}
		if err := dyn.Tracker().Update(gvr, obj, patchAction.GetNamespace()); err != nil {
			return true, nil, err
		}
		return true, obj, nil
	})
}

func newReconcilerWithFake() (*Reconciler, *fake.FakeDynamicClient, *stubPBClient) {
	scheme := runtime.NewScheme()
	dyn := fake.NewSimpleDynamicClient(scheme)
	pb := &stubPBClient{}
	return NewReconciler(dyn.Resource(k8s.LabEnvironmentGVR).Namespace(testNamespace), pb), dyn, pb
}

func TestToLabEnvironmentIncludesAssetSetup(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	a := Attempt{
		ID:       "a1",
		UserID:   "u1",
		UserName: "alice",
		LabID:    "rhcsa-lab1",
		Environment: EnvironmentSpec{
			Duration: 60,
			Assets: []Asset{
				{
					Name:           "server-0",
					Image:          "ubuntu",
					CPU:            "200m",
					Memory:         "256Mi",
					Disk:           "1Gi",
					Setup:          "echo hello",
					RelayProtocols: []string{"exec"},
				},
			},
		},
	}

	obj := r.toLabEnvironment(a)

	spec := obj.Object["spec"].(map[string]any)
	assets := spec["assets"].([]any)
	if len(assets) != 1 {
		t.Fatalf("len(assets) = %d", len(assets))
	}
	got := assets[0].(map[string]any)
	if got["setup"] != "echo hello" {
		t.Errorf("setup = %q, want %q", got["setup"], "echo hello")
	}
}

func TestToLabEnvironmentTypeAndUser(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	obj := r.toLabEnvironment(Attempt{ID: "a1", Environment: EnvironmentSpec{Assets: []Asset{
		{Name: "server-0", Type: "vm", User: "student"},
		{Name: "server-1"},
	}}})
	assets := obj.Object["spec"].(map[string]any)["assets"].([]any)
	if got := assets[0].(map[string]any)["type"]; got != "vm" {
		t.Errorf("type = %v, want vm", got)
	}
	if got := assets[0].(map[string]any)["user"]; got != "student" {
		t.Errorf("user = %v, want student", got)
	}
	for _, field := range []string{"type", "user"} {
		if got, ok := assets[1].(map[string]any)[field]; ok {
			t.Errorf("%s = %v, want it left to the CRD's default", field, got)
		}
	}
}

func TestToLabEnvironmentIncludesExercises(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	a := Attempt{
		ID:     "a1",
		UserID: "u1",
		LabID:  "rhcsa-lab1",
		Exercises: []Exercise{
			{ID: "1.1", Description: "Create a file", Type: "term", Asset: "server-0", Template: "test -f /tmp/x"},
			{ID: "1.2", Description: "No asset filter", Type: "term", Template: "echo hi"},
			{ID: "1.3", Description: "A script", Type: "check", Asset: "server-0", Path: "/etc/fstab", Template: "true"},
		},
	}

	obj := r.toLabEnvironment(a)

	spec := obj.Object["spec"].(map[string]any)
	exercises := spec["exercises"].([]any)
	if len(exercises) != 3 {
		t.Fatalf("len(exercises) = %d, want 3", len(exercises))
	}
	first := exercises[0].(map[string]any)
	if first["id"] != "1.1" || first["description"] != "Create a file" || first["type"] != "term" ||
		first["asset"] != "server-0" || first["template"] != "test -f /tmp/x" {
		t.Errorf("unexpected exercises[0]: %+v", first)
	}
	second := exercises[1].(map[string]any)
	if second["asset"] != "" {
		t.Errorf("exercises[1].asset = %q, want empty", second["asset"])
	}
	if third := exercises[2].(map[string]any); third["path"] != "/etc/fstab" {
		t.Errorf("exercises[2].path = %q", third["path"])
	}
}

func TestToLabEnvironmentEmptyExercisesIsEmptySlice(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	obj := r.toLabEnvironment(Attempt{ID: "a1"})
	spec := obj.Object["spec"].(map[string]any)
	exercises := spec["exercises"].([]any)
	if len(exercises) != 0 {
		t.Errorf("exercises = %v, want empty", exercises)
	}
}

func TestReconcileAttemptDecommissionedDeletesLabEnvironment(t *testing.T) {
	r, dyn, _ := newReconcilerWithFake()

	existing := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "lab.rootenv.io/v1alpha1",
		"kind":       "LabEnvironment",
		"metadata":   map[string]any{"name": "a1", "namespace": testNamespace},
	}}
	if err := dyn.Tracker().Create(k8s.LabEnvironmentGVR, existing, testNamespace); err != nil {
		t.Fatalf("Tracker().Create: %v", err)
	}

	r.ReconcileAttempt(context.Background(), Attempt{
		ID:           "a1",
		DesiredState: DesiredStateDecommissioned,
	})

	_, err := dyn.Resource(k8s.LabEnvironmentGVR).Namespace(testNamespace).Get(context.Background(), "a1", metav1.GetOptions{})
	if err == nil {
		t.Error("expected LabEnvironment to be deleted, but it still exists")
	}
}

func TestToLabEnvironmentFinalCheck(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	checks := []any{map[string]any{"id": "1", "description": "d", "scripts": []any{map[string]any{"asset": "server-0", "script": "true"}}}}
	spec := r.toLabEnvironment(Attempt{ID: "a1", FinalCheck: checks}).Object["spec"].(map[string]any)
	if !reflect.DeepEqual(spec["finalCheck"], checks) {
		t.Errorf("finalCheck = %v", spec["finalCheck"])
	}
	spec = r.toLabEnvironment(Attempt{ID: "a1"}).Object["spec"].(map[string]any)
	if got, ok := spec["finalCheck"]; ok {
		t.Errorf("finalCheck = %v, want none", got)
	}
}

func TestReconcileAttemptFinished(t *testing.T) {
	r, dyn, pb := newReconcilerWithFake()
	existing := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "lab.rootenv.io/v1alpha1",
		"kind":       "LabEnvironment",
		"metadata":   map[string]any{"name": "a1", "namespace": testNamespace},
		"spec":       map[string]any{"labId": "lab"},
	}}
	if err := dyn.Tracker().Create(k8s.LabEnvironmentGVR, existing, testNamespace); err != nil {
		t.Fatalf("Tracker().Create: %v", err)
	}

	r.ReconcileAttempt(context.Background(), Attempt{ID: "a1", LabID: "changed", DesiredState: DesiredStateFinished})

	obj, err := dyn.Resource(k8s.LabEnvironmentGVR).Namespace(testNamespace).Get(context.Background(), "a1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get LabEnvironment a1: %v", err)
	}
	want := map[string]any{"labId": "lab", "finished": true}
	if !reflect.DeepEqual(obj.Object["spec"], want) {
		t.Errorf("spec = %v, want %v", obj.Object["spec"], want)
	}
	if len(pb.patched) != 0 {
		t.Errorf("PocketBase patched with %v", pb.patched)
	}
}

func TestReconcileAttemptFinishedDoesNotCreateAnExpiredLab(t *testing.T) {
	r, dyn, pb := newReconcilerWithFake()
	applyAsCreateOrUpdate(dyn)

	r.ReconcileAttempt(context.Background(), Attempt{ID: "gone", DesiredState: DesiredStateFinished})

	if _, err := dyn.Tracker().Get(k8s.LabEnvironmentGVR, testNamespace, "gone"); err == nil {
		t.Error("the LabEnvironment was created again")
	}
	// Both, or the attempt would be resynced forever.
	for _, field := range []string{"current_state", "desired_state"} {
		if got := pb.patched["gone"][field]; got != DesiredStateDecommissioned {
			t.Errorf("%s = %v", field, got)
		}
	}
}

// stubPBClient is a minimal PocketBaseClient implementation for tests.
type stubPBClient struct {
	attempts []Attempt
	listErr  error
	patched  map[string]map[string]any
}

func (s *stubPBClient) ListActiveAttempts(_ context.Context) ([]Attempt, error) {
	return s.attempts, s.listErr
}

func (s *stubPBClient) PatchAttempt(_ context.Context, id string, patch map[string]any) error {
	if s.patched == nil {
		s.patched = make(map[string]map[string]any)
	}
	s.patched[id] = patch
	return nil
}

func TestReconcileAttemptDecommissionedNotFoundPatchesPocketBase(t *testing.T) {
	r, _, pb := newReconcilerWithFake()

	r.ReconcileAttempt(context.Background(), Attempt{
		ID:           "missing",
		DesiredState: DesiredStateDecommissioned,
	})

	if pb.patched["missing"]["current_state"] != DesiredStateDecommissioned {
		t.Errorf("expected PocketBase patched with decommissioned, got %v", pb.patched["missing"])
	}
}

func TestResyncAttemptsAppliesActiveAttempts(t *testing.T) {
	r, dyn, pb := newReconcilerWithFake()
	applyAsCreateOrUpdate(dyn)

	pb.attempts = []Attempt{
		{
			ID:           "a1",
			UserID:       "u1",
			LabID:        "rhcsa-lab1",
			DesiredState: "provisioned",
			Environment: EnvironmentSpec{
				Duration: 30,
				Assets:   []Asset{{Name: "server-0"}},
			},
		},
	}

	r.ResyncAttempts(context.Background())

	obj, err := dyn.Resource(k8s.LabEnvironmentGVR).Namespace(testNamespace).Get(context.Background(), "a1", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("Get LabEnvironment a1: %v", err)
	}
	spec := obj.Object["spec"].(map[string]any)
	if spec["labId"] != "rhcsa-lab1" {
		t.Errorf("labId = %v", spec["labId"])
	}
}

func TestToLabEnvironmentAllSpecFields(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	a := Attempt{
		ID:       "abc123",
		UserID:   "u1",
		UserName: "alice",
		LabID:    "rhcsa-lab1",
		Environment: EnvironmentSpec{
			Duration: 90,
			Assets: []Asset{
				{
					Name:           "server-0",
					Image:          "ubuntu:22.04",
					CPU:            "500m",
					Memory:         "512Mi",
					Disk:           "10Gi",
					Setup:          "apt-get install -y vim",
					RelayProtocols: []string{"ssh", "exec"},
				},
			},
		},
	}

	obj := r.toLabEnvironment(a)

	if obj.GetName() != "abc123" {
		t.Errorf("name = %q", obj.GetName())
	}
	spec := obj.Object["spec"].(map[string]any)
	if spec["ownerId"] != "u1" {
		t.Errorf("ownerId = %v", spec["ownerId"])
	}
	if spec["ownerName"] != "alice" {
		t.Errorf("ownerName = %v", spec["ownerName"])
	}
	if spec["labId"] != "rhcsa-lab1" {
		t.Errorf("labId = %v", spec["labId"])
	}
	if spec["ttl"] != 90 {
		t.Errorf("ttl = %v", spec["ttl"])
	}
	assets := spec["assets"].([]any)
	if len(assets) != 1 {
		t.Fatalf("len(assets) = %d", len(assets))
	}
	asset := assets[0].(map[string]any)
	for field, want := range map[string]any{
		"name": "server-0", "image": "ubuntu:22.04",
		"cpu": "500m", "memory": "512Mi", "disk": "10Gi",
		"setup": "apt-get install -y vim",
	} {
		if asset[field] != want {
			t.Errorf("asset.%s = %v, want %v", field, asset[field], want)
		}
	}
	protos := asset["protocols"].([]string)
	if len(protos) != 2 || protos[0] != "ssh" || protos[1] != "exec" {
		t.Errorf("protocols = %v", protos)
	}
}

func TestToLabEnvironmentNilProtocolsBecomesEmptySlice(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	obj := r.toLabEnvironment(Attempt{
		ID: "a1",
		Environment: EnvironmentSpec{
			Assets: []Asset{{Name: "server-0", RelayProtocols: nil}},
		},
	})
	spec := obj.Object["spec"].(map[string]any)
	assets := spec["assets"].([]any)
	protocols := assets[0].(map[string]any)["protocols"].([]string)
	if protocols == nil || len(protocols) != 0 {
		t.Errorf("protocols = %v, want empty non-nil slice", protocols)
	}
}

func TestToLabEnvironmentExtraDisks(t *testing.T) {
	r, _, _ := newReconcilerWithFake()
	obj := r.toLabEnvironment(Attempt{
		ID: "a1",
		Environment: EnvironmentSpec{
			Assets: []Asset{{Name: "server-0", ExtraDisks: []string{"2Gi", "1Gi"}}, {Name: "client"}},
		},
	})
	assets := obj.Object["spec"].(map[string]any)["assets"].([]any)
	disks, _ := assets[0].(map[string]any)["extraDisks"].([]string)
	if len(disks) != 2 || disks[0] != "2Gi" || disks[1] != "1Gi" {
		t.Errorf("extraDisks = %v", disks)
	}
	if _, found := assets[1].(map[string]any)["extraDisks"]; found {
		t.Error("extraDisks must be left out when there are none")
	}
}

func TestReconcileAttemptDecommissionedDoesNotPatchPocketBaseOnSuccess(t *testing.T) {
	r, dyn, pb := newReconcilerWithFake()

	existing := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "lab.rootenv.io/v1alpha1",
		"kind":       "LabEnvironment",
		"metadata":   map[string]any{"name": "a1", "namespace": testNamespace},
	}}
	if err := dyn.Tracker().Create(k8s.LabEnvironmentGVR, existing, testNamespace); err != nil {
		t.Fatalf("Tracker().Create: %v", err)
	}

	r.ReconcileAttempt(context.Background(), Attempt{
		ID:           "a1",
		DesiredState: DesiredStateDecommissioned,
	})

	if pb.patched != nil {
		t.Errorf("PocketBase should not be patched when LabEnvironment deleted successfully, got %v", pb.patched)
	}
}

func TestResyncAttemptsIgnoresListError(t *testing.T) {
	r, _, pb := newReconcilerWithFake()
	pb.listErr = fmt.Errorf("backend unavailable")

	// Should not panic or patch anything.
	r.ResyncAttempts(context.Background())

	if pb.patched != nil {
		t.Errorf("expected no patches on list error, got %v", pb.patched)
	}
}
