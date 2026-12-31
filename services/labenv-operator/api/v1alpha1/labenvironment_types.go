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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// LabEnvironmentSpec defines the desired state of LabEnvironment
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.finished) || !oldSelf.finished || (has(self.finished) && self.finished)",message="a finished lab cannot be continued"
type LabEnvironmentSpec struct {
	// OwnerId is the ID of the user who owns this lab environment.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9](?:[-A-Za-z0-9_.]*[A-Za-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	OwnerId string `json:"ownerId"`
	// OwnerName is the name of the user who owns this lab environment (for display purposes only).
	OwnerName string `json:"ownerName,omitempty"`
	// LabId identifies which lab definition to provision.
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9](?:[-A-Za-z0-9_.]*[A-Za-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	LabId string `json:"labId"`
	// TTL (minutes) is the time-to-live for this lab environment, after which it should be automatically deleted.
	// +kubebuilder:default=60
	TTL int32 `json:"ttl,omitempty"`
	// Assets is a list of assets that should be provisioned as part of this lab environment.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=10
	Assets []Asset `json:"assets"`
	// Exercises is a list of gradeable exercises extracted from the lab's task markdown.
	Exercises []Exercise `json:"exercises,omitempty"`
	// FinalCheck lists what is checked once after the user has finished the lab.
	// +listType=map
	// +listMapKey=id
	FinalCheck []FinalCheck `json:"finalCheck,omitempty"`
	// Finished means that the user has ended the work: relay-exec closes the terminals, and
	// relay-grader runs the final check. It cannot be taken back.
	Finished bool `json:"finished,omitempty"`
}

// Asset types.
const (
	AssetContainer = "container"
	AssetVM        = "vm"
)

// Asset is a single server of the lab environment: a container or a virtual machine.
// +kubebuilder:validation:XValidation:rule="!has(self.protocols) || self.protocols.all(p, (p in ['console', 'ssh']) == (self.type == 'vm'))",message="a vm has only the protocols console and ssh, and a container has neither"
// +kubebuilder:validation:XValidation:rule="!has(self.user) || self.type == 'vm'",message="only a vm has a user"
// +kubebuilder:validation:XValidation:rule="!has(self.extraDisks) || self.type == 'vm'",message="only a vm has extra disks"
type Asset struct {
	// Name is a unique identifier for this asset within the lab environment. It is also the
	// hostname under which the other assets of the environment reach it.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`
	Name string `json:"name"`
	// Type is what the asset runs as.
	// +kubebuilder:validation:Enum=container;vm
	// +kubebuilder:default=container
	Type string `json:"type,omitempty"`
	// Image specifies the lab image name. labenv-operator resolves it against the lab-images
	// ConfigMap; if no match is found, the name is used as-is (e.g. a public image like "ubuntu").
	// The image of a vm holds its disk (a KubeVirt containerDisk).
	Image string `json:"image"`
	// CPU limit for this asset, e.g. "500m" for 0.5 CPU cores. A vm sees it rounded up to whole cores.
	// +kubebuilder:default="100m"
	CPU string `json:"cpu,omitempty"`
	// Memory limit for this asset, e.g. "256Mi" for 256 MiB of memory. For a vm it is the memory of the guest.
	// +kubebuilder:default="128Mi"
	Memory string `json:"memory,omitempty"`
	// Disk is the ephemeral-storage limit for this asset (protects the host from disk exhaustion), e.g. "2Gi".
	// +kubebuilder:default="1Gi"
	Disk string `json:"disk,omitempty"`
	// ExtraDisks are the sizes of additional empty disks of a vm, e.g. ["2Gi", "2Gi"]. The guest sees
	// them as /dev/vdb, /dev/vdc and so on. They add to the ephemeral-storage limit.
	// +kubebuilder:validation:MaxItems=4
	ExtraDisks []string `json:"extraDisks,omitempty"`
	// Protocols is a list of protocols that should be enabled for this asset, e.g. ["exec", "http"].
	// +kubebuilder:validation:MaxItems=5
	// +kubebuilder:validation:items:Enum=exec;http;console;ssh
	Protocols []string `json:"protocols,omitempty"`
	// User is who the terminals of a vm log in as, root by default. A user that the image does
	// not have is created before setup runs.
	// +kubebuilder:validation:Pattern=`^[a-z_][-a-z0-9_]{0,31}$`
	User string `json:"user,omitempty"`
	// Setup is an optional shell script that runs right after the asset starts: as the image's
	// user in a container, as root in a vm. The terminal cannot be used until it succeeds; any
	// failed command stops the asset.
	Setup string `json:"setup,omitempty"`
}

// Exercise is a gradeable item embedded in a lab's task markdown, copied
// verbatim from the labs PocketBase record's `exercises` field via
// attempt-controller.
type Exercise struct {
	// ID identifies this exercise, computed as "<task#>.<exercise#>" at lab-sync time.
	ID string `json:"id"`
	// Description is shown to the user; never used by the grader itself.
	Description string `json:"description"`
	// Type is "term" for a pattern in the terminal's output, or "check" for a script that
	// relay-exec runs in the asset.
	Type string `json:"type"`
	// Asset is the server that the exercise is about. Type "check" needs it; for type "term"
	// empty means every terminal.
	Asset string `json:"asset,omitempty"`
	// Path is a file for type "check": the script runs when it changes. Without it the script
	// runs every few seconds.
	Path string `json:"path,omitempty"`
	// Template is a regular expression for type "term", satisfied once it matches the recent
	// output, or a shell script for type "check", satisfied once it succeeds.
	Template string `json:"template"`
}

// FinalCheck is one line of the final check. It passes when all of its scripts succeed.
type FinalCheck struct {
	// ID identifies this check within the lab.
	ID string `json:"id"`
	// Description is shown to the user after finishing.
	Description string `json:"description"`
	// Scripts run one after another in each asset.
	// +kubebuilder:validation:MinItems=1
	Scripts []FinalScript `json:"scripts"`
}

// FinalScript is a shell script that relay-exec runs in an asset, as root in a vm and as the
// image's user in a container.
type FinalScript struct {
	Asset  string `json:"asset"`
	Script string `json:"script"`
}

// LabEnvironmentStatus defines the observed state of LabEnvironment.
type LabEnvironmentStatus struct {
	// INSERT ADDITIONAL STATUS FIELD - define observed state of cluster
	// Important: Run "make" to regenerate code after modifying this file

	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the LabEnvironment resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Phase reflects overall labenv status
	// +optional
	Phase string `json:"phase,omitempty"`
	// ExpiresAt is the timestamp when the lab environment is scheduled to expire and be automatically deleted.
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`

	// TotalAssets shows total count of assets in this labenv
	TotalAssets int `json:"totalAssets,omitempty"`
	// ReadyAssets shows count of ready assets in this labenv
	ReadyAssets int `json:"readyAssets,omitempty"`
	// Ready shows human-readable counter
	Ready string `json:"ready,omitempty"`

	// Assets lists the state of each asset
	// +optional
	Assets []AssetStatus `json:"assets,omitempty"`

	// PassedExercises lists the IDs of exercises the user has passed. It is written by
	// relay-grader; the operator must not change it.
	// +listType=set
	// +optional
	PassedExercises []string `json:"passedExercises,omitempty"`

	// FinalCheck is the progress and the result of the final check. It is written by
	// relay-grader; the operator must not change it.
	// +optional
	FinalCheck *FinalCheckStatus `json:"finalCheck,omitempty"`
}

// FinalCheckStatus is copied to the attempt in PocketBase, where the user sees it.
type FinalCheckStatus struct {
	// +kubebuilder:validation:Enum=running;finished
	State string `json:"state"`
	// StartedAt limits how long relay-grader waits for servers that do not answer.
	StartedAt metav1.Time `json:"startedAt"`
	// +optional
	Checks []FinalCheckResult `json:"checks,omitempty"`
}

// FinalCheckResult is the result of one FinalCheck.
type FinalCheckResult struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	// State is "unreachable" when a server did not answer in time. This counts as not passed.
	// +kubebuilder:validation:Enum=checking;passed;failed;unreachable
	State string `json:"state"`
}

type AssetStatus struct {
	Name      string   `json:"name"`
	Phase     string   `json:"phase"`
	Reason    string   `json:"reason,omitempty"`
	Ready     bool     `json:"ready"`
	Protocols []string `json:"protocols,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]{1,40}$')",message="name must be 1-40 lowercase letters or digits"
// +kubebuilder:resource:scope=Namespaced,shortName=labenv
// +kubebuilder:selectablefield:JSONPath=`.spec.finished`
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.ready`
// +kubebuilder:printcolumn:name="Status",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Owner",type=string,JSONPath=`.spec.ownerName`,priority=1
// +kubebuilder:printcolumn:name="Lab",type=string,JSONPath=`.spec.labId`,priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:printcolumn:name="Expires At",type=string,JSONPath=`.status.expiresAt`

// LabEnvironment is the lab environment of one attempt. Its name is the attempt ID, which
// must not contain hyphens: relay relies on that to keep attempts apart.
type LabEnvironment struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of LabEnvironment
	// +required
	Spec LabEnvironmentSpec `json:"spec"`

	// status defines the observed state of LabEnvironment
	// +optional
	Status LabEnvironmentStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// LabEnvironmentList contains a list of LabEnvironment
type LabEnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []LabEnvironment `json:"items"`
}
