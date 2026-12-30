/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubevirtv1 "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	labv1alpha1 "github.com/alex-sviridov/rootenv/services/labenv-operator/api/v1alpha1"
)

const (
	phasePending     = "Pending"
	phaseDegraded    = "Degraded"
	phaseReady       = "Ready"
	phaseFailed      = "Failed"
	phaseTerminating = "Terminating"

	reasonNoCapacity = "NoCapacity"
	reasonInvalid    = "Invalid"

	// capacityRetry is how soon to try again when the labs namespace is full.
	capacityRetry = 15 * time.Second
)

// LabEnvironmentReconciler creates the pods and virtual machines of a lab environment, a Service that gives
// them short DNS names, and a NetworkPolicy that isolates them. All of them are owned by
// the LabEnvironment, so Kubernetes deletes them together with it.
type LabEnvironmentReconciler struct {
	client.Client
	Scheme *runtime.Scheme

	ClusterDomain string            // DNS domain of the cluster, usually "cluster.local"
	MaxLabCPU     resource.Quantity // CPU limit for all assets of one lab together
	MaxLabMemory  resource.Quantity // memory limit for all assets of one lab together

	VirtualMachines bool   // the cluster has KubeVirt, and labs may use it
	SSHPublicKey    string // lets relay-exec log in to virtual machines, in authorized_keys format
}

// The Role must be bound in the labs namespace; the operator has no cluster-wide permissions.
// +kubebuilder:rbac:groups=lab.rootenv.io,namespace=rootenv-labs,resources=labenvironments,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups=lab.rootenv.io,namespace=rootenv-labs,resources=labenvironments/status,verbs=patch
// +kubebuilder:rbac:groups=lab.rootenv.io,namespace=rootenv-labs,resources=labenvironments/finalizers,verbs=update
// +kubebuilder:rbac:groups="",namespace=rootenv-labs,resources=pods;services,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=networking.k8s.io,namespace=rootenv-labs,resources=networkpolicies,verbs=get;list;watch;create
// +kubebuilder:rbac:groups=kubevirt.io,namespace=rootenv-labs,resources=virtualmachineinstances,verbs=get;list;watch;create
// +kubebuilder:rbac:groups="",namespace=rootenv-labs,resources=secrets,verbs=create

func (r *LabEnvironmentReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var env labv1alpha1.LabEnvironment
	if err := r.Get(ctx, req.NamespacedName, &env); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !env.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	before := env.DeepCopy()
	if env.Status.ExpiresAt == nil {
		ttl := time.Duration(env.Spec.TTL) * time.Minute
		env.Status.ExpiresAt = &metav1.Time{Time: env.CreationTimestamp.Add(ttl)}
	}
	remaining := time.Until(env.Status.ExpiresAt.Time)
	if remaining <= 0 {
		logf.FromContext(ctx).Info("lab environment expired, deleting")
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, &env))
	}

	if err := r.checkSpec(&env); err != nil {
		env.Status.Phase = phaseFailed
		setReadyCondition(&env, metav1.ConditionFalse, "InvalidSpec", err.Error())
		return ctrl.Result{RequeueAfter: remaining}, r.patchStatus(ctx, &env, before)
	}

	// The policy comes first, so that pods never run without isolation.
	if err := r.ensure(ctx, &env, newNetworkPolicy(&env), &networkingv1.NetworkPolicy{}); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.ensure(ctx, &env, newService(&env), &corev1.Service{}); err != nil {
		return ctrl.Result{}, err
	}

	requeueAfter := remaining
	env.Status.Assets = nil
	for _, asset := range env.Spec.Assets {
		status, err := r.ensureAsset(ctx, &env, asset)
		if apierrors.IsInvalid(err) {
			// Trying again would not help, and the user would wait for nothing.
			logf.FromContext(ctx).Error(err, "asset refused by Kubernetes", "asset", asset.Name)
			status.Phase, status.Reason = phaseFailed, reasonInvalid
		} else if err != nil {
			return ctrl.Result{}, err
		}
		if status.Reason == reasonNoCapacity {
			requeueAfter = min(remaining, capacityRetry)
		}
		env.Status.Assets = append(env.Status.Assets, status)
	}
	summarize(&env)
	return ctrl.Result{RequeueAfter: requeueAfter}, r.patchStatus(ctx, &env, before)
}

// checkSpec refuses labs that cannot run, and protects the shared quota of the labs namespace
// from a single lab.
func (r *LabEnvironmentReconciler) checkSpec(env *labv1alpha1.LabEnvironment) error {
	var cpu, memory resource.Quantity
	for _, asset := range env.Spec.Assets {
		if asset.Type == labv1alpha1.AssetVM && !r.VirtualMachines {
			return fmt.Errorf("asset %s: virtual machines are turned off in this installation", asset.Name)
		}
		limits, err := assetLimits(asset)
		if err != nil {
			return err
		}
		cpu.Add(limits[corev1.ResourceCPU])
		memory.Add(limits[corev1.ResourceMemory])
	}
	if cpu.Cmp(r.MaxLabCPU) > 0 {
		return fmt.Errorf("assets need %s CPU, the limit for one lab is %s", cpu.String(), r.MaxLabCPU.String())
	}
	if memory.Cmp(r.MaxLabMemory) > 0 {
		return fmt.Errorf("assets need %s memory, the limit for one lab is %s", memory.String(), r.MaxLabMemory.String())
	}
	return nil
}

// ensure reads the object with desired's name into current. If there is none, it creates
// desired and leaves current empty.
func (r *LabEnvironmentReconciler) ensure(
	ctx context.Context, env *labv1alpha1.LabEnvironment, desired, current client.Object,
) error {
	if err := r.Get(ctx, client.ObjectKeyFromObject(desired), current); !apierrors.IsNotFound(err) {
		return err
	}
	return r.create(ctx, env, desired)
}

// create creates desired, unless it already exists, and makes env its owner.
func (r *LabEnvironmentReconciler) create(
	ctx context.Context, env *labv1alpha1.LabEnvironment, desired client.Object,
) error {
	if err := controllerutil.SetControllerReference(env, desired, r.Scheme); err != nil {
		return err
	}
	return client.IgnoreAlreadyExists(r.Create(ctx, desired))
}

// ensureAsset creates the asset's pod or virtual machine if needed and returns its status.
func (r *LabEnvironmentReconciler) ensureAsset(
	ctx context.Context, env *labv1alpha1.LabEnvironment, asset labv1alpha1.Asset,
) (labv1alpha1.AssetStatus, error) {
	if asset.Type == labv1alpha1.AssetVM {
		return r.ensureVM(ctx, env, asset)
	}
	status := labv1alpha1.AssetStatus{Name: asset.Name, Phase: phasePending, Protocols: asset.Protocols}

	desired, err := newPod(env, asset, r.ClusterDomain)
	if err != nil {
		return status, err
	}
	var pod corev1.Pod
	if err := r.ensure(ctx, env, desired, &pod); err != nil {
		if isQuotaExceeded(err) {
			status.Reason = reasonNoCapacity
			return status, nil
		}
		return status, err
	}

	if pod.Status.Phase != "" {
		status.Phase = string(pod.Status.Phase)
	}
	if !pod.DeletionTimestamp.IsZero() {
		status.Phase = phaseTerminating
	}
	status.Reason = containerReason(&pod)
	status.Ready = isPodReady(&pod)
	return status, nil
}

// isQuotaExceeded tells a full quota from missing permissions: both are "forbidden".
func isQuotaExceeded(err error) bool {
	return apierrors.IsForbidden(err) && strings.Contains(err.Error(), "exceeded quota")
}

func containerReason(pod *corev1.Pod) string {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			return cs.State.Waiting.Reason
		}
		if cs.State.Terminated != nil {
			return cs.State.Terminated.Reason
		}
	}
	return ""
}

func isPodReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}

// isStopped reports whether the asset ended. Assets are never restarted, so this is final.
// A failed setup script can also end in Succeeded: sshd, for example, exits with 0 when stopped.
func isStopped(asset labv1alpha1.AssetStatus) bool {
	return asset.Phase == string(corev1.PodFailed) || asset.Phase == string(corev1.PodSucceeded)
}

// summarize derives the overall status from the status of the assets.
func summarize(env *labv1alpha1.LabEnvironment) {
	var waiting, stopped []string
	for _, asset := range env.Status.Assets {
		if isStopped(asset) {
			stopped = append(stopped, strings.TrimSpace(asset.Name+" "+asset.Reason))
		}
		if !asset.Ready {
			waiting = append(waiting, strings.TrimSpace(asset.Name+" "+asset.Reason))
		}
	}
	total := len(env.Spec.Assets)
	ready := total - len(waiting)
	env.Status.TotalAssets = total
	env.Status.ReadyAssets = ready
	env.Status.Ready = fmt.Sprintf("%d/%d", ready, total)

	if len(stopped) > 0 {
		env.Status.Phase = phaseFailed
		setReadyCondition(env, metav1.ConditionFalse, "AssetsStopped", "stopped: "+strings.Join(stopped, ", "))
		return
	}
	if len(waiting) == 0 {
		env.Status.Phase = phaseReady
		setReadyCondition(env, metav1.ConditionTrue, "AllAssetsReady", "all assets are ready")
		return
	}
	env.Status.Phase = phaseDegraded
	if ready == 0 {
		env.Status.Phase = phasePending
	}
	setReadyCondition(env, metav1.ConditionFalse, "AssetsNotReady", "waiting for: "+strings.Join(waiting, ", "))
}

func setReadyCondition(env *labv1alpha1.LabEnvironment, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{
		Type: "Ready", Status: status, Reason: reason, Message: message,
	})
}

// patchStatus sends only the fields changed since before. relay-grader writes to the same
// status, and a full update would overwrite its passedExercises.
func (r *LabEnvironmentReconciler) patchStatus(ctx context.Context, env, before *labv1alpha1.LabEnvironment) error {
	if equality.Semantic.DeepEqual(env.Status, before.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Status().Patch(ctx, env, client.MergeFrom(before)))
}

// SetupWithManager sets up the controller with the Manager.
func (r *LabEnvironmentReconciler) SetupWithManager(mgr ctrl.Manager) error {
	builder := ctrl.NewControllerManagedBy(mgr).
		For(&labv1alpha1.LabEnvironment{}).
		Owns(&corev1.Pod{}).
		Owns(&corev1.Service{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Named("labenvironment")
	if r.VirtualMachines {
		builder = builder.Owns(&kubevirtv1.VirtualMachineInstance{})
	}
	return builder.Complete(r)
}
