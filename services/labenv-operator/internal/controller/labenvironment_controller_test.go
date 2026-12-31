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
	"os"
	"path/filepath"
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	kubevirtv1 "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	labv1alpha1 "github.com/alex-sviridov/rootenv/services/labenv-operator/api/v1alpha1"
)

const (
	labsNamespace = "rootenv-labs"
	operatorUser  = "operator"
)

// startOperator runs the operator as a user whose only permissions are the generated Role,
// bound in the labs namespace.
func startOperator() client.Client {
	GinkgoHelper()
	Expect(k8sClient.Create(ctx, &corev1.Namespace{Name: labsNamespace})).To(Succeed())

	data, err := os.ReadFile(filepath.Join(
		"..", "..", "..", "..", "deploy", "chart", "files", "labenv-operator", "role.yaml"))
	Expect(err).NotTo(HaveOccurred())
	var role rbacv1.Role
	Expect(yaml.UnmarshalStrict(data, &role)).To(Succeed())
	Expect(role.Kind).To(Equal("Role"))
	Expect(k8sClient.Create(ctx, &role)).To(Succeed())
	Expect(k8sClient.Create(ctx, &rbacv1.RoleBinding{
		Name: operatorUser, Namespace: labsNamespace,
		Subjects: []rbacv1.Subject{{Kind: "User", Name: operatorUser, APIGroup: rbacv1.GroupName}},
		RoleRef:  rbacv1.RoleRef{Kind: "Role", Name: role.Name, APIGroup: rbacv1.GroupName},
	})).To(Succeed())

	user, err := testEnv.AddUser(envtest.User{Name: operatorUser}, nil)
	Expect(err).NotTo(HaveOccurred())
	mgr, err := ctrl.NewManager(user.Config(), ctrl.Options{
		Scheme:  scheme.Scheme,
		Cache:   cache.Options{DefaultNamespaces: map[string]cache.Config{labsNamespace: {}}},
		Metrics: metricsserver.Options{BindAddress: "0"},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect((&LabEnvironmentReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		ClusterDomain:   "cluster.test",
		MaxLabCPU:       resource.MustParse("2"),
		MaxLabMemory:    resource.MustParse("4Gi"),
		VirtualMachines: true,
		SSHPublicKey:    "ssh-ed25519 AAAA",
	}).SetupWithManager(mgr)).To(Succeed())
	go func() {
		defer GinkgoRecover()
		Expect(mgr.Start(ctx)).To(Succeed())
	}()

	operatorClient, err := client.New(user.Config(), client.Options{Scheme: scheme.Scheme})
	Expect(err).NotTo(HaveOccurred())
	return operatorClient
}

func newEnv(name string, assets ...labv1alpha1.Asset) *labv1alpha1.LabEnvironment {
	return &labv1alpha1.LabEnvironment{
		Name: name, Namespace: labsNamespace,
		Spec: labv1alpha1.LabEnvironmentSpec{OwnerId: "owner", LabId: "lab", Assets: assets},
	}
}

func asset(name string) labv1alpha1.Asset {
	return labv1alpha1.Asset{Name: name, Image: "ubuntu"}
}

func vmAsset(name string) labv1alpha1.Asset {
	return labv1alpha1.Asset{
		Name: name, Type: labv1alpha1.AssetVM, Image: "centos", CPU: "1500m", Memory: "1Gi", Disk: "5Gi",
		Protocols: []string{"console"},
	}
}

func key(name string) client.ObjectKey {
	return client.ObjectKey{Namespace: labsNamespace, Name: name}
}

var _ = Describe("LabEnvironment operator", Ordered, func() {
	var operatorClient client.Client

	BeforeAll(func() { operatorClient = startOperator() })

	BeforeEach(func() {
		SetDefaultEventuallyTimeout(10 * time.Second)
	})

	getEnv := func(g Gomega, name string) *labv1alpha1.LabEnvironment {
		var env labv1alpha1.LabEnvironment
		g.Expect(k8sClient.Get(ctx, key(name), &env)).To(Succeed())
		return &env
	}
	getPod := func(name string) *corev1.Pod {
		GinkgoHelper()
		var pod corev1.Pod
		Eventually(func() error { return k8sClient.Get(ctx, key(name), &pod) }).Should(Succeed())
		return &pod
	}
	readyMessage := func(env *labv1alpha1.LabEnvironment) string {
		condition := meta.FindStatusCondition(env.Status.Conditions, "Ready")
		if condition == nil {
			return ""
		}
		return condition.Message
	}
	markReady := func(name string) {
		GinkgoHelper()
		pod := getPod(name)
		pod.Status.Phase = corev1.PodRunning
		pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
	}

	It("creates isolated pods that reach each other by short names", func() {
		bastion := asset("bastion")
		bastion.Setup = "useradd engineer"
		env := newEnv("shape1", bastion, asset("app-1"))
		Expect(k8sClient.Create(ctx, env)).To(Succeed())

		pod := getPod("a-shape1-bastion")
		app := getPod("a-shape1-app-1")
		Expect(pod.Spec.Hostname).To(Equal("bastion"))
		Expect(pod.Spec.Subdomain).To(Equal("a-shape1"))
		Expect(pod.Spec.DNSConfig.Searches).To(ConsistOf("a-shape1.rootenv-labs.svc.cluster.test"))
		Expect(*pod.Spec.AutomountServiceAccountToken).To(BeFalse())
		Expect(*pod.Spec.HostUsers).To(BeFalse())
		Expect(*pod.Spec.EnableServiceLinks).To(BeFalse())

		By("running the image's own command and the setup script")
		main := pod.Spec.Containers[0]
		Expect(main.Command).To(BeEmpty())
		Expect(main.Stdin).To(BeTrue())
		Expect(main.Lifecycle.PostStart.Exec.Command).To(Equal(
			[]string{"/bin/sh", "-exc", "exec >/proc/1/fd/1 2>&1\nuseradd engineer"}))
		Expect(app.Spec.Containers[0].Lifecycle).To(BeNil())

		var svc corev1.Service
		Expect(k8sClient.Get(ctx, key("a-shape1"), &svc)).To(Succeed())
		Expect(svc.Spec.ClusterIP).To(Equal(corev1.ClusterIPNone))
		Expect(svc.Spec.Selector).To(Equal(map[string]string{attemptLabel: "shape1"}))

		var policy networkingv1.NetworkPolicy
		Expect(k8sClient.Get(ctx, key("a-shape1"), &policy)).To(Succeed())
		own := metav1.LabelSelector{MatchLabels: map[string]string{attemptLabel: "shape1"}}
		Expect(policy.Spec).To(Equal(networkingv1.NetworkPolicySpec{
			PodSelector: own,
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{From: []networkingv1.NetworkPolicyPeer{{PodSelector: &own}}}},
			Egress:      []networkingv1.NetworkPolicyEgressRule{{To: []networkingv1.NetworkPolicyPeer{{PodSelector: &own}}}},
		}))

		By("owning everything it creates, so that deletion cleans up")
		for _, obj := range []client.Object{pod, &svc, &policy} {
			Expect(metav1.IsControlledBy(obj, env)).To(BeTrue(), obj.GetName())
			Expect(obj.GetLabels()).To(HaveKeyWithValue(attemptLabel, "shape1"))
		}
	})

	It("keeps attempts of the same lab apart", func() {
		Expect(k8sClient.Create(ctx, newEnv("same1", asset("main")))).To(Succeed())
		Expect(k8sClient.Create(ctx, newEnv("same2", asset("main")))).To(Succeed())
		Expect(getPod("a-same1-main").Labels).To(HaveKeyWithValue(attemptLabel, "same1"))
		Expect(getPod("a-same2-main").Labels).To(HaveKeyWithValue(attemptLabel, "same2"))
	})

	It("reports readiness and keeps exercises passed in the grader", func() {
		Expect(k8sClient.Create(ctx, newEnv("status1", asset("one"), asset("two")))).To(Succeed())
		Eventually(func(g Gomega) {
			env := getEnv(g, "status1")
			g.Expect(env.Status.Phase).To(Equal(phasePending))
			g.Expect(env.Status.ExpiresAt.Time).To(Equal(env.CreationTimestamp.Add(time.Hour)))
		}).Should(Succeed())

		By("writing passedExercises the way relay-grader does")
		patch := client.RawPatch("application/merge-patch+json", []byte(`{"status":{"passedExercises":["1.1"]}}`))
		Expect(k8sClient.Status().Patch(ctx, newEnv("status1"), patch)).To(Succeed())

		markReady("a-status1-one")
		Eventually(func(g Gomega) {
			env := getEnv(g, "status1")
			g.Expect(env.Status.Phase).To(Equal(phaseDegraded))
			g.Expect(env.Status.Ready).To(Equal("1/2"))
			g.Expect(readyMessage(env)).To(Equal("waiting for: two"))
		}).Should(Succeed())

		markReady("a-status1-two")
		Eventually(func(g Gomega) {
			env := getEnv(g, "status1")
			g.Expect(env.Status.Phase).To(Equal(phaseReady))
			g.Expect(env.Status.PassedExercises).To(Equal([]string{"1.1"}))
		}).Should(Succeed())
	})

	It("keeps the final check of the grader and never continues a finished lab", func() {
		env := newEnv("final1", asset("one"))
		env.Spec.FinalCheck = []labv1alpha1.FinalCheck{{
			ID: "1", Description: "d", Scripts: []labv1alpha1.FinalScript{{Asset: "one", Script: "true"}},
		}}
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		getPod("a-final1-one")

		patchSpec := func(patch string) error {
			return k8sClient.Patch(ctx, newEnv("final1"), client.RawPatch("application/merge-patch+json", []byte(patch)))
		}
		Expect(patchSpec(`{"spec":{"finished":true}}`)).To(Succeed())
		for _, patch := range []string{`{"spec":{"finished":false}}`, `{"spec":{"finished":null}}`} {
			Expect(patchSpec(patch)).To(MatchError(ContainSubstring("a finished lab cannot be continued")))
		}

		By("finding finished labs the way the relays do")
		Expect(k8sClient.Create(ctx, newEnv("final2", asset("one")))).To(Succeed())
		var finished labv1alpha1.LabEnvironmentList
		Expect(k8sClient.List(ctx, &finished, client.MatchingFields{"spec.finished": "true"})).To(Succeed())
		Expect(finished.Items).To(HaveLen(1))
		Expect(finished.Items[0].Name).To(Equal("final1"))

		By("writing the result the way relay-grader does")
		result := `{"status":{"finalCheck":{"state":"finished","startedAt":"2026-12-31T12:00:00Z",
			"checks":[{"id":"1","description":"d","state":"passed"}]}}}`
		patch := client.RawPatch("application/merge-patch+json", []byte(result))
		Expect(k8sClient.Status().Patch(ctx, newEnv("final1"), patch)).To(Succeed())

		markReady("a-final1-one")
		Eventually(func(g Gomega) {
			env := getEnv(g, "final1")
			g.Expect(env.Status.Phase).To(Equal(phaseReady))
			g.Expect(env.Status.FinalCheck.Checks).To(Equal([]labv1alpha1.FinalCheckResult{{ID: "1", Description: "d", State: "passed"}}))
		}).Should(Succeed())
	})

	DescribeTable("fails the lab when an asset stops", func(name string, phase corev1.PodPhase) {
		Expect(k8sClient.Create(ctx, newEnv(name, asset("one"), asset("two")))).To(Succeed())
		markReady("a-" + name + "-one")
		pod := getPod("a-" + name + "-two")
		pod.Status.Phase = phase
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
		Eventually(func(g Gomega) {
			env := getEnv(g, name)
			g.Expect(env.Status.Phase).To(Equal(phaseFailed))
			g.Expect(readyMessage(env)).To(Equal("stopped: two"))
		}).Should(Succeed())
	},
		Entry("with an error", "stopped1", corev1.PodFailed),
		Entry("with exit code 0", "stopped2", corev1.PodSucceeded),
	)

	DescribeTable("refuses labs with bad resource limits", func(name, cpu, memory, message string) {
		first, second := asset("one"), asset("two")
		second.CPU, second.Memory = cpu, memory
		Expect(k8sClient.Create(ctx, newEnv(name, first, second))).To(Succeed())
		Eventually(func(g Gomega) {
			env := getEnv(g, name)
			g.Expect(env.Status.Phase).To(Equal(phaseFailed))
			g.Expect(readyMessage(env)).To(ContainSubstring(message))
		}).Should(Succeed())
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, key("a-"+name+"-one"), &corev1.Pod{}))).To(BeTrue())
	},
		Entry("too much CPU", "limit1", "1950m", "128Mi", "limit for one lab is 2"),
		Entry("too much memory", "limit2", "100m", "4Gi", "limit for one lab is 4Gi"),
		Entry("not a quantity", "limit3", "lots", "128Mi", `asset two: invalid cpu limit "lots"`),
		Entry("negative", "limit4", "-1", "128Mi", `asset two: invalid cpu limit "-1"`),
	)

	It("fails the lab when Kubernetes refuses an asset, and still creates the others", func() {
		refused := asset("one")
		refused.Image = " ubuntu"
		Expect(k8sClient.Create(ctx, newEnv("refused1", refused, asset("two")))).To(Succeed())
		getPod("a-refused1-two")
		Eventually(func(g Gomega) {
			env := getEnv(g, "refused1")
			g.Expect(env.Status.Phase).To(Equal(phaseFailed))
			g.Expect(readyMessage(env)).To(Equal("stopped: one " + reasonInvalid))
		}).Should(Succeed())
	})

	It("waits for capacity when the namespace quota is used up", func() {
		quota := &corev1.ResourceQuota{
			Name: "labs", Namespace: labsNamespace,
			Spec: corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("1")}},
		}
		Expect(k8sClient.Create(ctx, quota)).To(Succeed())
		// There is no quota controller in envtest, so the status is filled in here.
		quota.Status = corev1.ResourceQuotaStatus{
			Hard: quota.Spec.Hard,
			Used: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("1")},
		}
		Expect(k8sClient.Status().Update(ctx, quota)).To(Succeed())

		Expect(k8sClient.Create(ctx, newEnv("full1", asset("main")))).To(Succeed())
		Eventually(func(g Gomega) {
			env := getEnv(g, "full1")
			g.Expect(env.Status.Phase).To(Equal(phasePending))
			g.Expect(readyMessage(env)).To(Equal("waiting for: main " + reasonNoCapacity))
		}).Should(Succeed())

		By("creating the pod by itself once there is room")
		Expect(k8sClient.Delete(ctx, quota)).To(Succeed())
		Eventually(func() error { return k8sClient.Get(ctx, key("a-full1-main"), &corev1.Pod{}) }).
			WithTimeout(2 * capacityRetry).Should(Succeed())
	})

	It("deletes expired environments", func() {
		Expect(k8sClient.Create(ctx, newEnv("expired1", asset("main")))).To(Succeed())
		// The operator's first status update would overwrite the date set below.
		Eventually(func(g Gomega) {
			g.Expect(getEnv(g, "expired1").Status.ExpiresAt).NotTo(BeNil())
		}).Should(Succeed())
		patch := client.RawPatch("application/merge-patch+json", []byte(`{"status":{"expiresAt":"2020-01-01T00:00:00Z"}}`))
		Expect(k8sClient.Status().Patch(ctx, newEnv("expired1"), patch)).To(Succeed())
		Eventually(func() bool {
			return apierrors.IsNotFound(k8sClient.Get(ctx, key("expired1"), &labv1alpha1.LabEnvironment{}))
		}).Should(BeTrue())
	})

	DescribeTable("rejects names that are unsafe in pod names and URLs", func(env *labv1alpha1.LabEnvironment) {
		Expect(apierrors.IsInvalid(k8sClient.Create(ctx, env))).To(BeTrue())
	},
		Entry("hyphen in attempt", newEnv("mine-x", asset("main"))),
		Entry("dot in attempt", newEnv("mine.x", asset("main"))),
		Entry("path in asset", newEnv("names1", asset("x/../y"))),
		Entry("uppercase asset", newEnv("names2", asset("Main"))),
		Entry("duplicate assets", newEnv("names3", asset("main"), asset("main"))),
	)

	getVM := func(name string) *kubevirtv1.VirtualMachineInstance {
		GinkgoHelper()
		var vm kubevirtv1.VirtualMachineInstance
		Eventually(func() error { return k8sClient.Get(ctx, key(name), &vm) }).Should(Succeed())
		return &vm
	}
	setVMStatus := func(name string, status kubevirtv1.VirtualMachineInstanceStatus) {
		GinkgoHelper()
		vm := getVM(name)
		vm.Status = status
		Expect(k8sClient.Update(ctx, vm)).To(Succeed())
	}

	It("creates a virtual machine that is reached and isolated like a pod", func() {
		server := vmAsset("server-0")
		server.Setup = "systemctl enable --now nfs-server\nfalse"
		env := newEnv("vm1", server, asset("client"))
		Expect(k8sClient.Create(ctx, env)).To(Succeed())
		getPod("a-vm1-client")

		vm := getVM("a-vm1-server-0")
		Expect(metav1.IsControlledBy(vm, env)).To(BeTrue())
		Expect(vm.Labels).To(HaveKeyWithValue(attemptLabel, "vm1"))
		Expect(vm.Spec.Hostname).To(Equal("server-0"))
		Expect(vm.Spec.Subdomain).To(Equal("a-vm1"))
		Expect(vm.Spec.DNSConfig.Searches).To(ConsistOf("a-vm1.rootenv-labs.svc.cluster.test"))
		Expect(vm.Spec.Domain.CPU.Cores).To(BeEquivalentTo(2))
		Expect(vm.Spec.Domain.Memory.Guest.String()).To(Equal("1Gi"))
		Expect(vm.Spec.Domain.Resources.Limits).To(HaveLen(3))
		Expect(vm.Spec.Volumes[0].ContainerDisk.Image).To(Equal("centos"))

		By("passing the setup script through a Secret")
		var secret corev1.Secret
		Expect(k8sClient.Get(ctx, key(vm.Spec.Volumes[1].CloudInitNoCloud.UserDataSecretRef.Name), &secret)).To(Succeed())
		Expect(metav1.IsControlledBy(&secret, env)).To(BeTrue())
		userData := string(secret.Data["userdata"])
		Expect(userData).To(HavePrefix("#cloud-config\n"))
		var config struct {
			BootCmd    []string                                      `json:"bootcmd"`
			WriteFiles []struct{ Path, Content, Permissions string } `json:"write_files"`
		}
		Expect(yaml.Unmarshal([]byte(userData), &config)).To(Succeed())
		Expect(config.WriteFiles[0].Content).To(Equal(server.Setup))
		Expect(config.WriteFiles[0].Permissions).To(Equal("0600"))
		Expect(config.BootCmd[0]).To(HavePrefix("LAB_USER='root'\n"))
		Expect(config.BootCmd[0]).NotTo(ContainSubstring("ssh"))
	})

	It("adds empty disks between the system disk and cloud-init", func() {
		server := vmAsset("server-0")
		server.ExtraDisks = []string{"2Gi", "3Gi"}
		vm, err := newVM(newEnv("disks1", server), server, "cluster.test")
		Expect(err).NotTo(HaveOccurred())

		names := make([]string, 0, 4)
		for i, disk := range vm.Spec.Domain.Devices.Disks {
			Expect(vm.Spec.Volumes[i].Name).To(Equal(disk.Name))
			names = append(names, disk.Name)
		}
		Expect(names).To(Equal([]string{"root", "extra-1", "extra-2", "cloud-init"}))
		Expect(vm.Spec.Domain.Devices.Disks[1].Serial).To(Equal("extra-1"))
		Expect(vm.Spec.Volumes[1].EmptyDisk.Capacity.String()).To(Equal("2Gi"))
		Expect(vm.Spec.Domain.Devices.Disks[3].Disk.ReadOnly).To(BeTrue())
		Expect(vm.Spec.Domain.Resources.Limits.StorageEphemeral().String()).To(Equal("10Gi"))
	})

	DescribeTable("checks extra disks", func(name string, asset labv1alpha1.Asset, count int, valid bool) {
		asset.ExtraDisks = slices.Repeat([]string{"512Mi"}, count)
		err := k8sClient.Create(ctx, newEnv(name, asset))
		if valid {
			Expect(err).NotTo(HaveOccurred())
		} else {
			Expect(apierrors.IsInvalid(err)).To(BeTrue())
		}
	},
		Entry("of a vm", "disks2", vmAsset("main"), 4, true),
		Entry("of a container", "disks3", asset("main"), 1, false),
		Entry("too many", "disks4", vmAsset("main"), 5, false),
	)

	DescribeTable("refuses an extra disk without a usable size", func(size string) {
		server := vmAsset("main")
		server.ExtraDisks = []string{size}
		_, err := assetLimits(server)
		Expect(err).To(MatchError(ContainSubstring("invalid size of an extra disk")))
	},
		Entry("not a size", "big"),
		Entry("negative", "-1Gi"),
		Entry("too small", "1Ki"),
	)

	It("lets relay-exec log in over SSH as the user of the lab", func() {
		server := vmAsset("server-0")
		server.Protocols = []string{"ssh", "console"}
		server.User = "student"
		userData, err := cloudInit(server, "a-x1-server-0", "ssh-ed25519 AAAA")
		Expect(err).NotTo(HaveOccurred())
		var config struct {
			BootCmd []string `json:"bootcmd"`
		}
		Expect(yaml.Unmarshal(userData, &config)).To(Succeed())
		Expect(config.BootCmd[0]).To(And(
			HavePrefix("LAB_USER='student'\n"),
			ContainSubstring("MACHINE='a-x1-server-0'\nSSH_KEY='ssh-ed25519 AAAA'\n"),
			HaveSuffix(bootSSHScript),
		))
	})

	DescribeTable("follows the state of a virtual machine",
		func(name string, status kubevirtv1.VirtualMachineInstanceStatus, phase, message string) {
			Expect(k8sClient.Create(ctx, newEnv(name, vmAsset("main")))).To(Succeed())
			setVMStatus("a-"+name+"-main", status)
			Eventually(func(g Gomega) {
				env := getEnv(g, name)
				g.Expect(env.Status.Phase).To(Equal(phase))
				g.Expect(readyMessage(env)).To(Equal(message))
			}).Should(Succeed())
		},
		Entry("starting", "vmstate1", kubevirtv1.VirtualMachineInstanceStatus{Phase: kubevirtv1.Scheduling},
			phasePending, "waiting for: main"),
		Entry("running", "vmstate2", kubevirtv1.VirtualMachineInstanceStatus{Phase: kubevirtv1.Running},
			phaseReady, "all assets are ready"),
		Entry("turned off, for example by a failed setup", "vmstate3",
			kubevirtv1.VirtualMachineInstanceStatus{Phase: kubevirtv1.Succeeded}, phaseFailed, "stopped: main"),
		Entry("over the namespace quota", "vmstate4", kubevirtv1.VirtualMachineInstanceStatus{
			Phase: kubevirtv1.Pending,
			Conditions: []kubevirtv1.VirtualMachineInstanceCondition{{
				Type: kubevirtv1.VirtualMachineInstanceSynchronized, Status: corev1.ConditionFalse,
				Reason: "FailedCreate", Message: `pods "virt-launcher-x" is forbidden: exceeded quota: labs`,
			}},
		}, phasePending, "waiting for: main "+reasonNoCapacity),
	)

	It("refuses virtual machines when they are turned off", func() {
		r := &LabEnvironmentReconciler{MaxLabCPU: resource.MustParse("2"), MaxLabMemory: resource.MustParse("4Gi")}
		Expect(r.checkSpec(newEnv("vmoff", vmAsset("main")))).To(MatchError(ContainSubstring("turned off")))
	})

	DescribeTable("rejects protocols that the asset type cannot offer", func(asset labv1alpha1.Asset, protocol string) {
		asset.Protocols = []string{protocol}
		Expect(apierrors.IsInvalid(k8sClient.Create(ctx, newEnv("protocols1", asset)))).To(BeTrue())
	},
		Entry("exec into a vm", vmAsset("main"), "exec"),
		Entry("console of a container", asset("main"), "console"),
		Entry("ssh into a container", asset("main"), "ssh"),
	)

	DescribeTable("checks the user", func(name string, asset labv1alpha1.Asset, user string, valid bool) {
		asset.User = user
		asset.Protocols = nil
		err := k8sClient.Create(ctx, newEnv(name, asset))
		if valid {
			Expect(err).NotTo(HaveOccurred())
		} else {
			Expect(apierrors.IsInvalid(err)).To(BeTrue())
		}
	},
		Entry("of a vm", "user1", vmAsset("main"), "student", true),
		Entry("of a container", "user2", asset("main"), "student", false),
		Entry("that would be a shell command", "user3", vmAsset("main"), "a; reboot", false),
		Entry("that would leave the directory", "user4", vmAsset("main"), "../x", false),
	)

	It("has no access outside the labs namespace", func() {
		Expect(apierrors.IsForbidden(operatorClient.List(ctx, &corev1.NamespaceList{}))).To(BeTrue())
		Expect(apierrors.IsForbidden(operatorClient.List(ctx, &corev1.PodList{}))).To(BeTrue())
		Expect(apierrors.IsForbidden(operatorClient.List(ctx, &corev1.SecretList{}, client.InNamespace(labsNamespace)))).To(BeTrue())
		pod := &corev1.Pod{
			Name: "x", Namespace: "default",
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "x", Image: "x"}}},
		}
		Expect(apierrors.IsForbidden(operatorClient.Create(context.Background(), pod))).To(BeTrue())
	})
})
