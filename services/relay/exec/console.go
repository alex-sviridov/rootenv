package exec

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// redraw is Ctrl+L. A serial console does not repeat old output, so without it the screen
// stays empty until the user presses a key.
const redraw = "\x0c"

func consoleURL(host, namespace, vmName string) string {
	return strings.TrimRight(host, "/") + "/apis/subresources.kubevirt.io/v1/namespaces/" +
		url.PathEscape(namespace) + "/virtualmachineinstances/" + url.PathEscape(vmName) + "/console"
}

// Console implements Execer with the serial console of a KubeVirt virtual machine. The machine
// has one console: a new connection closes the previous one.
type Console struct {
	host   string
	client *http.Client
}

// NewConsole creates a Console using the in-cluster ServiceAccount.
func NewConsole() (*Console, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	cfg.NextProtos = []string{"http/1.1"} // HTTP/2 has no WebSocket upgrade
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return &Console{host: cfg.Host, client: client}, nil
}

// Exec connects to the console until either side closes it. A serial line knows nothing about
// the size of the window, so resize is not used.
func (c *Console) Exec(ctx context.Context, target Target, stdin io.Reader, stdout, _ io.Writer, _ <-chan remotecommand.TerminalSize) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ws, _, err := websocket.Dial(ctx, consoleURL(c.host, target.Namespace, target.Name()), &websocket.DialOptions{
		HTTPClient:   c.client,
		Subprotocols: []string{"plain.kubevirt.io"},
	})
	if err != nil {
		return err
	}
	defer func() { _ = ws.CloseNow() }()
	console := websocket.NetConn(ctx, ws, websocket.MessageBinary)

	if _, err := io.WriteString(console, redraw); err != nil {
		return err
	}
	go func() {
		defer cancel()
		_, _ = io.Copy(console, stdin)
	}()
	_, err = io.Copy(stdout, console)
	if errors.Is(err, io.EOF) { // KubeVirt drops the connection without a WebSocket close
		return nil
	}
	return err
}
