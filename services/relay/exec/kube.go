package exec

import (
	"context"
	"io"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"net/url"
	"strings"
)

// podExecURL builds the Kubernetes API URL for pod exec without importing
// k8s.io/client-go/kubernetes, k8s.io/client-go/kubernetes/scheme, or k8s.io/api/core/v1.
// Those packages register every API group type at init time, bloating the binary by ~10 MB.
func podExecURL(host, namespace, podName string) *url.URL {
	host = strings.TrimRight(host, "/")
	u, _ := url.Parse(host + "/api/v1/namespaces/" + url.PathEscape(namespace) + "/pods/" + url.PathEscape(podName) + "/exec")
	q := url.Values{
		"command": {"/bin/sh"},
		"stdin":   {"true"},
		"stdout":  {"true"},
		"stderr":  {"true"},
		"tty":     {"true"},
	}
	u.RawQuery = q.Encode()
	return u
}

// chanSizeQueue implements remotecommand.TerminalSizeQueue over a channel.
type chanSizeQueue struct {
	ch <-chan remotecommand.TerminalSize
}

func (q *chanSizeQueue) Next() *remotecommand.TerminalSize {
	sz, ok := <-q.ch
	if !ok {
		return nil
	}
	return &sz
}

// KubeExecer implements Execer using a real Kubernetes in-cluster client.
type KubeExecer struct {
	config *rest.Config
}

// NewKubeExecer creates an Execer using the in-cluster ServiceAccount.
func NewKubeExecer() (*KubeExecer, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	return &KubeExecer{config: cfg}, nil
}

func (k *KubeExecer) Exec(ctx context.Context, target Target, stdin io.Reader, stdout, stderr io.Writer, resize <-chan remotecommand.TerminalSize) error {
	// An SPDY transport keeps its connection in a field. Sharing one would let simultaneous
	// sessions end up in each other's terminals.
	exec, err := remotecommand.NewSPDYExecutor(k.config, "POST", podExecURL(k.config.Host, target.Namespace, target.Name()))
	if err != nil {
		return err
	}
	return exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            stdout,
		Stderr:            stderr,
		Tty:               true,
		TerminalSizeQueue: &chanSizeQueue{ch: resize},
	})
}
