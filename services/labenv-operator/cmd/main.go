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

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	kubevirtv1 "kubevirt.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	labv1alpha1 "github.com/alex-sviridov/rootenv/services/labenv-operator/api/v1alpha1"
	"github.com/alex-sviridov/rootenv/services/labenv-operator/internal/controller"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(labv1alpha1.AddToScheme(scheme))
	utilruntime.Must(kubevirtv1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

func main() {
	if err := run(); err != nil {
		setupLog.Error(err, "operator failed")
		os.Exit(1)
	}
}

func run() error {
	labsNamespace := flag.String("labs-namespace", "", "Namespace with lab environments. Required.")
	clusterDomain := flag.String("cluster-domain", "cluster.local", "DNS domain of the cluster.")
	maxLabCPU := resource.QuantityValue{Quantity: resource.MustParse("2")}
	flag.Var(&maxLabCPU, "max-lab-cpu", "CPU limit for all assets of one lab together.")
	maxLabMemory := resource.QuantityValue{Quantity: resource.MustParse("4Gi")}
	flag.Var(&maxLabMemory, "max-lab-memory", "Memory limit for all assets of one lab together.")
	virtualMachines := flag.Bool("virtual-machines", false, "Allow assets of type vm. Needs KubeVirt in the cluster.")
	sshKeyFile := flag.String("ssh-key-file", "",
		"Private SSH key of relay-exec. Its public part is allowed to log in to virtual machines. Required for them.")
	metricsAddr := flag.String("metrics-bind-address", "0", "Address for plain HTTP metrics, or 0 to disable them.")
	probeAddr := flag.String("health-probe-bind-address", ":8081", "Address for health probes.")
	leaderElect := flag.Bool("leader-elect", false, "Make sure that only one replica is active.")
	opts := zap.Options{Development: true}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	if *labsNamespace == "" {
		return errors.New("--labs-namespace is required")
	}
	var sshPublicKey string
	if *virtualMachines {
		var err error
		if sshPublicKey, err = readPublicKey(*sshKeyFile); err != nil {
			return fmt.Errorf("--ssh-key-file: %w", err)
		}
	}
	config, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(config, ctrl.Options{
		Scheme:                 scheme,
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{*labsNamespace: {}}},
		Metrics:                metricsserver.Options{BindAddress: *metricsAddr},
		HealthProbeBindAddress: *probeAddr,
		LeaderElection:         *leaderElect,
		LeaderElectionID:       "49f1dc1e.rootenv.io",
	})
	if err != nil {
		return err
	}

	if err := (&controller.LabEnvironmentReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		ClusterDomain:   *clusterDomain,
		MaxLabCPU:       maxLabCPU.Quantity,
		MaxLabMemory:    maxLabMemory.Quantity,
		VirtualMachines: *virtualMachines,
		SSHPublicKey:    sshPublicKey,
	}).SetupWithManager(mgr); err != nil {
		return err
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}
	setupLog.Info("starting", "labsNamespace", *labsNamespace)
	return mgr.Start(ctrl.SetupSignalHandler())
}

// readPublicKey returns the public part of a private key in the format of authorized_keys.
func readPublicKey(privateKeyFile string) (string, error) {
	data, err := os.ReadFile(privateKeyFile)
	if err != nil {
		return "", err
	}
	key, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey()))), nil
}
