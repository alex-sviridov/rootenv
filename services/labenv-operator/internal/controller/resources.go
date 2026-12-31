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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	labv1alpha1 "github.com/alex-sviridov/rootenv/services/labenv-operator/api/v1alpha1"
)

const attemptLabel = "rootenv.io/attempt"

// attemptName names the objects shared by all assets of an attempt. The prefix is needed
// because a Service name must start with a letter, and attempt IDs may start with a digit.
func attemptName(env *labv1alpha1.LabEnvironment) string {
	return "a-" + env.Name
}

// podName is also the name of a virtual machine. It must match podName in
// services/relay/exec/backend.go.
func podName(env *labv1alpha1.LabEnvironment, asset string) string {
	return attemptName(env) + "-" + asset
}

func objectMeta(env *labv1alpha1.LabEnvironment, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: env.Namespace,
		Labels: map[string]string{
			attemptLabel:            env.Name,
			"rootenv.io/owner-id":   env.Spec.OwnerId,
			"rootenv.io/lab-id":     env.Spec.LabId,
			"rootenv.io/managed-by": "labenv-operator",
		},
		Annotations: map[string]string{"rootenv.io/owner-name": env.Spec.OwnerName},
	}
}

// newNetworkPolicy lets the pods of an attempt talk only to each other. Access to DNS is
// allowed by a policy for the whole namespace, which is part of the deployment.
func newNetworkPolicy(env *labv1alpha1.LabEnvironment) *networkingv1.NetworkPolicy {
	attemptPods := metav1.LabelSelector{MatchLabels: map[string]string{attemptLabel: env.Name}}
	peers := []networkingv1.NetworkPolicyPeer{{PodSelector: &attemptPods}}
	return &networkingv1.NetworkPolicy{
		ObjectMeta: objectMeta(env, attemptName(env)),
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: attemptPods,
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: peers}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{To: peers}},
		},
	}
}

// newService gives every pod of the attempt the DNS name
// <asset>.a-<attempt>.<namespace>.svc.<cluster domain>.
func newService(env *labv1alpha1.LabEnvironment) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: objectMeta(env, attemptName(env)),
		Spec: corev1.ServiceSpec{
			ClusterIP:                corev1.ClusterIPNone,
			Selector:                 map[string]string{attemptLabel: env.Name},
			PublishNotReadyAddresses: true,
		},
	}
}

func searchDomain(env *labv1alpha1.LabEnvironment, clusterDomain string) string {
	return fmt.Sprintf("%s.%s.svc.%s", attemptName(env), env.Namespace, clusterDomain)
}

func newPod(env *labv1alpha1.LabEnvironment, asset labv1alpha1.Asset, clusterDomain string) (*corev1.Pod, error) {
	image, err := loadLabImageRef(asset.Image)
	if err != nil {
		return nil, err
	}
	limits, err := assetLimits(asset)
	if err != nil {
		return nil, err
	}

	pod := &corev1.Pod{
		ObjectMeta: objectMeta(env, podName(env, asset.Name)),
		Spec: corev1.PodSpec{
			// Hostname and Subdomain create the pod's DNS name, and the search domain
			// makes the short form work: "ssh bastion".
			Hostname:  asset.Name,
			Subdomain: attemptName(env),
			DNSConfig: &corev1.PodDNSConfig{
				Searches: []string{searchDomain(env, clusterDomain)},
			},
			// A lab pod is not restarted: its state would be lost anyway.
			RestartPolicy:                 corev1.RestartPolicyNever,
			TerminationGracePeriodSeconds: new(int64(1)),
			// Root in the container is an unprivileged user on the node.
			HostUsers:                    new(false),
			AutomountServiceAccountToken: new(false),
			EnableServiceLinks:           new(false),
			SecurityContext: &corev1.PodSecurityContext{
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name:            "main",
				Image:           image,
				ImagePullPolicy: corev1.PullIfNotPresent,
				// Keeps images whose command is a shell, such as "ubuntu", from exiting.
				Stdin:     true,
				Lifecycle: setupHook(asset.Setup),
				Resources: corev1.ResourceRequirements{Limits: limits},
			}},
		},
	}
	pod.Labels["rootenv.io/asset"] = asset.Name
	return pod, nil
}

// setupHook runs the setup script next to the image's own command. The pod does not become
// ready until the script succeeds, and is stopped if it fails. Kubernetes drops the output of
// hooks, so the script writes to the container's log and prints its commands there.
func setupHook(script string) *corev1.Lifecycle {
	if script == "" {
		return nil
	}
	return &corev1.Lifecycle{PostStart: &corev1.LifecycleHandler{
		Exec: &corev1.ExecAction{Command: []string{"/bin/sh", "-exc", "exec >/proc/1/fd/1 2>&1\n" + script}},
	}}
}

func assetLimits(asset labv1alpha1.Asset) (corev1.ResourceList, error) {
	limits := corev1.ResourceList{}
	for name, value := range map[corev1.ResourceName]string{
		corev1.ResourceCPU:              asset.CPU,
		corev1.ResourceMemory:           asset.Memory,
		corev1.ResourceEphemeralStorage: asset.Disk,
	} {
		quantity, err := resource.ParseQuantity(value)
		if err != nil || quantity.Sign() <= 0 {
			return nil, fmt.Errorf("asset %s: invalid %s limit %q", asset.Name, name, value)
		}
		limits[name] = quantity
	}
	extraDisks, err := extraDiskSizes(asset)
	if err != nil {
		return nil, err
	}
	// KubeVirt does not count them. A guest that fills its disks would be evicted.
	storage := limits[corev1.ResourceEphemeralStorage]
	for _, size := range extraDisks {
		storage.Add(size)
	}
	limits[corev1.ResourceEphemeralStorage] = storage
	return limits, nil
}

// minExtraDisk is the smallest disk that KubeVirt can create.
var minExtraDisk = resource.MustParse("1Mi")

func extraDiskSizes(asset labv1alpha1.Asset) ([]resource.Quantity, error) {
	var sizes []resource.Quantity
	for _, value := range asset.ExtraDisks {
		size, err := resource.ParseQuantity(value)
		if err != nil || size.Cmp(minExtraDisk) < 0 {
			return nil, fmt.Errorf("asset %s: invalid size of an extra disk %q", asset.Name, value)
		}
		sizes = append(sizes, size)
	}
	return sizes, nil
}
