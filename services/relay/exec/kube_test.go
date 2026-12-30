package exec

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"
)

// fakePods is a Kubernetes API server where every pod prints its own exec path and exits.
func fakePods(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := httpstream.Handshake(r, w, []string{"v4.channel.k8s.io"}); err != nil {
			return
		}
		streams := make(chan httpstream.Stream, 5)
		conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
			streams <- s
			return nil
		})
		if conn == nil {
			return
		}
		defer func() { _ = conn.Close() }()
		byType := map[string]httpstream.Stream{}
		for range 4 { // error, stdin, stdout, resize: a terminal has no stderr
			select {
			case s := <-streams:
				byType[s.Headers().Get("streamType")] = s
			case <-time.After(5 * time.Second):
				return
			}
		}
		_, _ = io.WriteString(byType["stdout"], r.URL.Path)
		_ = byType["stdout"].Close()
		_ = byType["error"].Close()
		<-conn.CloseChan()
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestKubeExecer_never_mixes_up_terminals(t *testing.T) {
	k := &KubeExecer{config: &rest.Config{Host: fakePods(t).URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			target := Target{Namespace: "ns", AttemptID: "x1", Asset: fmt.Sprintf("server-%d", i)}
			stdin, _ := io.Pipe()
			resize := make(chan remotecommand.TerminalSize)
			close(resize)
			var stdout bytes.Buffer
			if err := k.Exec(ctx, target, stdin, &stdout, io.Discard, resize); err != nil {
				t.Errorf("%s: %v", target.Asset, err)
			}
			if got, want := stdout.String(), "/api/v1/namespaces/ns/pods/"+target.Name()+"/exec"; got != want {
				t.Errorf("%s is connected to %q", target.Asset, got)
			}
		})
	}
	wg.Wait()
}

func TestPodExecURL(t *testing.T) {
	tests := []struct {
		name      string
		host      string
		namespace string
		podName   string
		want      string
	}{
		{
			name:      "basic",
			host:      "https://10.96.0.1:6443",
			namespace: "rootenv-lab-atm_abc",
			podName:   "workstation",
			want:      "https://10.96.0.1:6443/api/v1/namespaces/rootenv-lab-atm_abc/pods/workstation/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
		{
			name:      "host with trailing slash stripped",
			host:      "https://apiserver:443/",
			namespace: "ns",
			podName:   "pod",
			want:      "https://apiserver:443/api/v1/namespaces/ns/pods/pod/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
		{
			name:      "host with multiple trailing slashes",
			host:      "https://apiserver:443///",
			namespace: "ns",
			podName:   "pod",
			want:      "https://apiserver:443/api/v1/namespaces/ns/pods/pod/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
		{
			name:      "namespace with underscores and hyphens",
			host:      "https://10.0.0.1:6443",
			namespace: "rootenv-lab-atm_xyz-123",
			podName:   "my-pod",
			want:      "https://10.0.0.1:6443/api/v1/namespaces/rootenv-lab-atm_xyz-123/pods/my-pod/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
		{
			name:      "host with path prefix",
			host:      "https://apiserver:6443/k8s/cluster",
			namespace: "ns",
			podName:   "pod",
			want:      "https://apiserver:6443/k8s/cluster/api/v1/namespaces/ns/pods/pod/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
		{
			name:      "pod name cannot escape its path segment",
			host:      "https://apiserver",
			namespace: "ns",
			podName:   "a-mine-x/../a-other-bastion",
			want:      "https://apiserver/api/v1/namespaces/ns/pods/a-mine-x%2F..%2Fa-other-bastion/exec?command=%2Fbin%2Fsh&stderr=true&stdin=true&stdout=true&tty=true",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := podExecURL(tc.host, tc.namespace, tc.podName)
			if got.String() != tc.want {
				t.Errorf("podExecURL:\n got  %s\n want %s", got.String(), tc.want)
			}
		})
	}
}
