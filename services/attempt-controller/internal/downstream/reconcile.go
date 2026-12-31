package downstream

import (
	"context"
	"log"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
)

const (
	DesiredStateFinished       = "finished"
	DesiredStateDecommissioned = "decommissioned"
)

// PocketBaseClient is the subset of the PocketBase HTTP client that the
// Reconciler needs. Keeping it narrow here means upstream sync can add its own
// interface without touching this one.
type PocketBaseClient interface {
	ListActiveAttempts(ctx context.Context) ([]Attempt, error)
	PatchAttempt(ctx context.Context, id string, patch map[string]any) error
}

// Attempt is the controller's internal domain type. It is populated by the
// pocketbase package (which maps AttemptRecord → Attempt) and carries
// controller-set fields (DecommissionReason) without json tags.
type Attempt struct {
	ID                 string
	UserID             string
	UserName           string
	LabID              string
	DesiredState       string
	DecommissionReason string
	Environment        EnvironmentSpec
	Exercises          []Exercise
	FinalCheck         []any // passed on as it is; labs-sync.py and the CRD validate it
}

type EnvironmentSpec struct {
	Duration int     `json:"duration"`
	Assets   []Asset `json:"assets"`
}

type Asset struct {
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Image          string   `json:"image"`
	CPU            string   `json:"cpu"`
	Memory         string   `json:"memory"`
	Disk           string   `json:"disk"`
	ExtraDisks     []string `json:"extraDisks"`
	User           string   `json:"user"`
	Setup          string   `json:"setup"`
	RelayProtocols []string `json:"protocols"`
}

// Exercise is a gradeable item embedded in a lab's task markdown, extracted
// by scripts/labs_sync_exercises.py at sync time.
type Exercise struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Asset       string `json:"asset,omitempty"`
	Path        string `json:"path,omitempty"`
	Template    string `json:"template"`
}

// Reconciler applies attempt state to Kubernetes LabEnvironment resources.
type Reconciler struct {
	labEnvs dynamic.ResourceInterface
	pb      PocketBaseClient
}

func NewReconciler(labEnvs dynamic.ResourceInterface, pb PocketBaseClient) *Reconciler {
	return &Reconciler{labEnvs: labEnvs, pb: pb}
}

// toLabEnvironment translates an Attempt into a LabEnvironment custom resource
// (lab.rootenv.io/v1alpha1). Field names must be kept in sync with
// LabEnvironmentSpec/Asset/Exercise in services/labenv-operator/api/v1alpha1/labenvironment_types.go.
func (r *Reconciler) toLabEnvironment(a Attempt) *unstructured.Unstructured {
	assets := make([]any, 0, len(a.Environment.Assets))
	for _, assetItem := range a.Environment.Assets {
		protocols := assetItem.RelayProtocols
		if protocols == nil {
			protocols = []string{}
		}
		asset := map[string]any{
			"name":      assetItem.Name,
			"image":     assetItem.Image,
			"cpu":       assetItem.CPU,
			"memory":    assetItem.Memory,
			"disk":      assetItem.Disk,
			"setup":     assetItem.Setup,
			"protocols": protocols,
		}
		if assetItem.Type != "" { // the default is up to the CRD, which does not accept ""
			asset["type"] = assetItem.Type
		}
		if assetItem.User != "" { // same
			asset["user"] = assetItem.User
		}
		if len(assetItem.ExtraDisks) > 0 { // the CRD accepts the field only for a vm
			asset["extraDisks"] = assetItem.ExtraDisks
		}
		assets = append(assets, asset)
	}
	exercises := make([]any, 0, len(a.Exercises))
	for _, ex := range a.Exercises {
		exercise := map[string]any{
			"id":          ex.ID,
			"description": ex.Description,
			"type":        ex.Type,
			"asset":       ex.Asset,
			"template":    ex.Template,
		}
		if ex.Path != "" {
			exercise["path"] = ex.Path
		}
		exercises = append(exercises, exercise)
	}
	spec := map[string]any{
		"ownerId":   a.UserID,
		"ownerName": a.UserName,
		"labId":     a.LabID,
		"ttl":       a.Environment.Duration,
		"assets":    assets,
		"exercises": exercises,
	}
	if len(a.FinalCheck) > 0 {
		spec["finalCheck"] = a.FinalCheck
	}
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "lab.rootenv.io/v1alpha1",
			"kind":       "LabEnvironment",
			"metadata": map[string]any{
				"name": a.ID,
			},
			"spec": spec,
		},
	}
}

func (r *Reconciler) ReconcileAttempt(ctx context.Context, a Attempt) {
	if a.DesiredState == DesiredStateDecommissioned {
		log.Printf("attempt %s: decommission requested (reason: %s), deleting LabEnvironment", a.ID, a.DecommissionReason)
		err := r.labEnvs.Delete(ctx, a.ID, metav1.DeleteOptions{})
		if apierrors.IsNotFound(err) {
			// LabEnvironment never existed or was already deleted — upstream
			// won't fire a Delete event, so patch PocketBase directly.
			if patchErr := r.pb.PatchAttempt(ctx, a.ID, map[string]any{"current_state": DesiredStateDecommissioned}); patchErr != nil {
				log.Printf("attempt %s: failed to mark decommissioned: %v", a.ID, patchErr)
			} else {
				log.Printf("attempt %s: LabEnvironment not found, marked decommissioned", a.ID)
			}
		} else if err != nil {
			log.Printf("attempt %s: failed to delete LabEnvironment: %v", a.ID, err)
		}
		return
	}
	if a.DesiredState == DesiredStateFinished {
		r.finish(ctx, a.ID)
		return
	}

	obj := r.toLabEnvironment(a)
	_, err := r.labEnvs.Apply(ctx, a.ID, obj, metav1.ApplyOptions{
		FieldManager: "attempt-controller",
		Force:        true,
	})
	if err != nil {
		log.Printf("attempt %s: failed to apply LabEnvironment: %v", a.ID, err)
		return
	}
	log.Printf("attempt %s: applied LabEnvironment", a.ID)
}

// finish only patches: applying would create a lab again that has expired meanwhile.
func (r *Reconciler) finish(ctx context.Context, id string) {
	_, err := r.labEnvs.Patch(ctx, id, types.MergePatchType, []byte(`{"spec":{"finished":true}}`), metav1.PatchOptions{})
	if apierrors.IsNotFound(err) {
		patch := map[string]any{"current_state": DesiredStateDecommissioned, "desired_state": DesiredStateDecommissioned}
		if err := r.pb.PatchAttempt(ctx, id, patch); err != nil {
			log.Printf("attempt %s: failed to mark decommissioned: %v", id, err)
			return
		}
		log.Printf("attempt %s: finished, but the LabEnvironment is gone, marked decommissioned", id)
		return
	}
	if err != nil {
		log.Printf("attempt %s: failed to finish LabEnvironment: %v", id, err)
		return
	}
	log.Printf("attempt %s: finished", id)
}

func (r *Reconciler) ResyncAttempts(ctx context.Context) {
	attempts, err := r.pb.ListActiveAttempts(ctx)
	if err != nil {
		log.Printf("resync: list attempts failed: %v", err)
		return
	}
	for _, a := range attempts {
		r.ReconcileAttempt(ctx, a)
	}
}
