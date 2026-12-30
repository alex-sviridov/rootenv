package exec

import (
	"context"
	"io"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"net/url"
	"strconv"
	"strings"
)

// podExecURL builds the Kubernetes API URL for pod exec without importing
// k8s.io/client-go/kubernetes, k8s.io/client-go/kubernetes/scheme, or k8s.io/api/core/v1.
// Those packages register every API group type at init time, bloating the binary by ~10 MB.
func podExecURL(host, namespace, podName string, command []string, tty bool) *url.URL {
	host = strings.TrimRight(host, "/")
	u, _ := url.Parse(host + "/api/v1/namespaces/" + url.PathEscape(namespace) + "/pods/" + url.PathEscape(podName) + "/exec")
	q := url.Values{
		"command": command,
		"stdin":   {"true"},
		"stdout":  {"true"},
		"tty":     {strconv.FormatBool(tty)},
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

func (k *KubeExecer) Exec(ctx context.Context, target Target, stdin io.Reader, stdout io.Writer, resize <-chan remotecommand.TerminalSize) error {
	// An SPDY transport keeps its connection in a field. Sharing one would let simultaneous
	// sessions end up in each other's terminals.
	exec, err := remotecommand.NewSPDYExecutor(k.config, "POST", podExecURL(k.config.Host, target.Namespace, target.Name(), []string{"/bin/sh"}, true))
	if err != nil {
		return err
	}
	return exec.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            stdout,
		Tty:               true,
		TerminalSizeQueue: &chanSizeQueue{ch: resize},
	})
}

// Run implements Runner. Kubernetes runs the command as the user of the image.
func (k *KubeExecer) Run(ctx context.Context, target Target, command []string, stdin io.Reader, stdout io.Writer) error {
	exec, err := remotecommand.NewSPDYExecutor(k.config, "POST",
		podExecURL(k.config.Host, target.Namespace, target.Name(), command, false))
	if err != nil {
		return err
	}
	return exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout})
}
