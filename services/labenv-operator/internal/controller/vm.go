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
					Disks: []kubevirtv1.Disk{
						{Name: "root", DiskDevice: virtio},
						{Name: "cloud-init", DiskDevice: virtio},
					},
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
			Volumes: []kubevirtv1.Volume{
				{Name: "root",
					ContainerDisk: &kubevirtv1.ContainerDiskSource{Image: image, ImagePullPolicy: corev1.PullIfNotPresent}},
				{Name: "cloud-init",
					CloudInitNoCloud: &kubevirtv1.CloudInitNoCloudSource{
						UserDataSecretRef: &corev1.LocalObjectReference{Name: name},
					}},
			},
		},
	}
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

const (
	// defaultUser must match defaultSSHUser in services/relay/exec/sshuser.go.
	defaultUser = "root"

	// createUser, holdConsole and allowSSH run on every boot, before anyone can log in.
	createUser = `id "$USER" || useradd -m -s /bin/bash "$USER"
`
	// holdConsole makes the serial console wait for the setup script and then opens a shell.
	holdConsole = `mkdir -p /etc/systemd/system/serial-getty@.service.d
cat > /etc/systemd/system/serial-getty@.service.d/rootenv.conf <<'EOF'
[Service]
TimeoutStartSec=infinity
ExecStartPre=/bin/sh -c 'until [ -e /var/lib/rootenv/ready ]; do sleep 1; done'
ExecStart=
ExecStart=-/sbin/agetty --autologin $USER --noclear --keep-baud 115200 %I xterm-256color
EOF
systemctl daemon-reload
`
	// allowSSH lets relay-exec log in as the user, and nobody else. The key is not in the home
	// directory, where the user may delete it. A login ends with status 75, which relay-exec knows
	// as "try again", until the setup script has succeeded, and if relay-exec is looking for
	// another machine: the key is the same everywhere, and addresses are used again. Refusing the
	// key instead would make sshd block relay-exec for too many failures.
	allowSSH = `mkdir -p /etc/ssh/rootenv /etc/ssh/sshd_config.d
cat > "/etc/ssh/rootenv/$USER" <<'EOF'
restrict,pty,command="[ \"$SSH_ORIGINAL_COMMAND\" = $MACHINE ] && [ -e /var/lib/rootenv/ready ] || exit 75; exec $SHELL -l" $KEY
EOF
echo 'AuthorizedKeysFile .ssh/authorized_keys /etc/ssh/rootenv/%u' > /etc/ssh/sshd_config.d/00-rootenv.conf
`
	// runSetup runs once, at the end of the first boot. Turning the machine off is how the
	// operator learns that the script failed.
	runSetup = `install -m 600 /dev/null /var/log/rootenv-setup.log
if sh -ex /var/lib/rootenv/setup.sh > /var/log/rootenv-setup.log 2>&1; then
  touch /var/lib/rootenv/ready
else
  # /dev/console may be a screen that the machine does not have.
  for tty in $(cat /sys/class/tty/console/active); do
    cat /var/log/rootenv-setup.log > "/dev/$tty"
  done
  sync
  poweroff
fi
`
)

// cloudInit sets up the machine. relay-exec must ask for it by its name.
func cloudInit(asset labv1alpha1.Asset, name, sshPublicKey string) ([]byte, error) {
	user := cmp.Or(asset.User, defaultUser)
	boot := createUser + holdConsole
	if slices.Contains(asset.Protocols, "ssh") {
		boot += allowSSH
	}
	boot = strings.NewReplacer("$USER", user, "$MACHINE", name, "$KEY", sshPublicKey).Replace(boot)
	config, err := yaml.Marshal(map[string]any{
		"bootcmd": []string{boot},
		"write_files": []map[string]string{{
			"path": "/var/lib/rootenv/setup.sh", "content": asset.Setup, "permissions": "0600",
		}},
		"runcmd": []string{runSetup},
	})
	return append([]byte("#cloud-config\n"), config...), err
}
