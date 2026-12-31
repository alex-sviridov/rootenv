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
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kubevirtv1 "kubevirt.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	labv1alpha1 "github.com/alex-sviridov/rootenv/services/labenv-operator/api/v1alpha1"
)

// ensureVM creates the asset's virtual machine if needed and returns its status.
func (r *LabEnvironmentReconciler) ensureVM(
	ctx context.Context, env *labv1alpha1.LabEnvironment, asset labv1alpha1.Asset,
) (labv1alpha1.AssetStatus, error) {
	status := labv1alpha1.AssetStatus{Name: asset.Name, Phase: phasePending, Protocols: asset.Protocols}

	desired, err := newVM(env, asset, r.ClusterDomain)
	if err != nil {
		return status, err
	}
	var vm kubevirtv1.VirtualMachineInstance
	err = r.Get(ctx, client.ObjectKeyFromObject(desired), &vm)
	if apierrors.IsNotFound(err) {
		secret, err := newCloudInitSecret(env, asset, r.SSHPublicKey)
		if err != nil {
			return status, err
		}
		if err := r.create(ctx, env, secret); err != nil {
			return status, err
		}
		return status, r.create(ctx, env, desired)
	}
	if err != nil {
		return status, err
	}

	switch vm.Status.Phase {
	case kubevirtv1.Running, kubevirtv1.Succeeded, kubevirtv1.Failed:
		status.Phase = string(vm.Status.Phase)
	}
	if !vm.DeletionTimestamp.IsZero() {
		status.Phase = phaseTerminating
	}
	status.Reason = vmReason(&vm)
	// The user may watch the machine boot. The login prompt waits for the setup script, see
	// cloudInit.
	status.Ready = status.Phase == string(kubevirtv1.Running)
	return status, nil
}

// vmReason explains why KubeVirt cannot start the machine. KubeVirt tries again by itself.
func vmReason(vm *kubevirtv1.VirtualMachineInstance) string {
	for _, c := range vm.Status.Conditions {
		if c.Type == kubevirtv1.VirtualMachineInstanceSynchronized && c.Status == corev1.ConditionFalse {
			if strings.Contains(c.Message, "exceeded quota") {
				return reasonNoCapacity
			}
			return c.Reason
		}
	}
	return ""
}

// newVM returns a virtual machine that lives like a lab pod: it starts once, is never
// restarted and keeps nothing.
func newVM(
	env *labv1alpha1.LabEnvironment, asset labv1alpha1.Asset, clusterDomain string,
) (*kubevirtv1.VirtualMachineInstance, error) {
	image, err := loadLabImageRef(asset.Image)
	if err != nil {
		return nil, err
	}
	limits, err := assetLimits(asset)
	if err != nil {
		return nil, err
	}
	extraDisks, err := extraDiskSizes(asset)
	if err != nil {
		return nil, err
	}

	name := podName(env, asset.Name)
	cpu, memory := limits[corev1.ResourceCPU], limits[corev1.ResourceMemory]
	virtio := kubevirtv1.DiskDevice{Disk: &kubevirtv1.DiskTarget{Bus: kubevirtv1.DiskBusVirtio}}
	vm := &kubevirtv1.VirtualMachineInstance{
		ObjectMeta: objectMeta(env, name),
		Spec: kubevirtv1.VirtualMachineInstanceSpec{
			Hostname:                      asset.Name,
			Subdomain:                     attemptName(env),
			DNSConfig:                     &corev1.PodDNSConfig{Searches: []string{searchDomain(env, clusterDomain)}},
			TerminationGracePeriodSeconds: new(int64(0)),
			Domain: kubevirtv1.DomainSpec{
				CPU:    &kubevirtv1.CPU{Cores: uint32(cpu.Value())}, // Value rounds up
				Memory: &kubevirtv1.Memory{Guest: &memory},
				// KubeVirt adds its own overhead to the memory limit.
				Resources: kubevirtv1.ResourceRequirements{Limits: limits},
				Devices: kubevirtv1.Devices{
					AutoattachGraphicsDevice: new(false),
					// Keeps the output of a failed setup script in the pod's log.
					LogSerialConsole: new(true),
					Rng:              &kubevirtv1.Rng{},
					Disks:            []kubevirtv1.Disk{{Name: "root", DiskDevice: virtio}},
					// The machine stays behind the pod's address, so the network policy and
					// the Service work as they do for pods.
					Interfaces: []kubevirtv1.Interface{{
						Name:       "default",
						Masquerade: &kubevirtv1.InterfaceMasquerade{},
					}},
				},
			},
			Networks: []kubevirtv1.Network{{
				Name: "default",
				Pod:  &kubevirtv1.PodNetwork{},
			}},
			Volumes: []kubevirtv1.Volume{{
				Name: "root",
				ContainerDisk: &kubevirtv1.ContainerDiskSource{
					Image: image, ImagePullPolicy: corev1.PullIfNotPresent,
				},
			}},
		},
	}
	addDisk := func(disk kubevirtv1.Disk, source kubevirtv1.VolumeSource) {
		vm.Spec.Domain.Devices.Disks = append(vm.Spec.Domain.Devices.Disks, disk)
		vm.Spec.Volumes = append(vm.Spec.Volumes, kubevirtv1.Volume{Name: disk.Name, VolumeSource: source})
	}
	// The guest names the disks in this order: the extra ones start at /dev/vdb.
	for i, size := range extraDisks {
		disk := fmt.Sprintf("extra-%d", i+1)
		// LVM remembers a disk by its serial number.
		addDisk(kubevirtv1.Disk{Name: disk, Serial: disk, DiskDevice: virtio},
			kubevirtv1.VolumeSource{EmptyDisk: &kubevirtv1.EmptyDiskSource{Capacity: size}})
	}
	// Read-only, because it looks like one more disk to practice on.
	addDisk(kubevirtv1.Disk{Name: "cloud-init",
		Disk: &kubevirtv1.DiskTarget{Bus: kubevirtv1.DiskBusVirtio, ReadOnly: true},
	}, kubevirtv1.VolumeSource{CloudInitNoCloud: &kubevirtv1.CloudInitNoCloudSource{
		UserDataSecretRef: &corev1.LocalObjectReference{Name: name},
	}})
	vm.Labels["rootenv.io/asset"] = asset.Name
	return vm, nil
}

// newCloudInitSecret is needed because cloud-init data inside the machine's spec is limited to
// 2048 bytes.
func newCloudInitSecret(
	env *labv1alpha1.LabEnvironment, asset labv1alpha1.Asset, sshPublicKey string,
) (*corev1.Secret, error) {
	name := podName(env, asset.Name)
	userData, err := cloudInit(asset, name, sshPublicKey)
	if err != nil {
		return nil, err
	}
	return &corev1.Secret{
		ObjectMeta: objectMeta(env, name),
		Data:       map[string][]byte{"userdata": userData},
	}, nil
}

// defaultUser must match defaultSSHUser in services/relay/exec/labenv.go.
const defaultUser = "root"

var (
	//go:embed vm/boot.sh
	bootScript string
	//go:embed vm/boot-ssh.sh
	bootSSHScript string
	//go:embed vm/setup.sh
	setupScript string
)

// cloudInit sets up the machine. relay-exec must ask for it by its name.
func cloudInit(asset labv1alpha1.Asset, name, sshPublicKey string) ([]byte, error) {
	boot := fmt.Sprintf("LAB_USER='%s'\n", cmp.Or(asset.User, defaultUser)) + bootScript
	if slices.Contains(asset.Protocols, "ssh") {
		boot += fmt.Sprintf("MACHINE='%s'\nSSH_KEY='%s'\n", name, sshPublicKey) + bootSSHScript
	}
	config, err := yaml.Marshal(map[string]any{
		"bootcmd": []string{boot},
		"write_files": []map[string]string{{
			"path": "/var/lib/rootenv/setup.sh", "content": asset.Setup, "permissions": "0600",
		}},
		"runcmd": []string{setupScript},
	})
	return append([]byte("#cloud-config\n"), config...), err
}
