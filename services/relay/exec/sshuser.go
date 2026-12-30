package exec

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"k8s.io/client-go/rest"
)

// defaultSSHUser must match the user labenv-operator sets up when a lab does not name one.
const defaultSSHUser = "root"

// SSHUsers looks up in the attempt's LabEnvironment who logs in to a server.
type SSHUsers struct {
	host   string
	client *http.Client
}

// NewSSHUsers uses the in-cluster ServiceAccount.
func NewSSHUsers() (*SSHUsers, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	cfg.Timeout = 5 * time.Second
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return &SSHUsers{host: strings.TrimRight(cfg.Host, "/"), client: client}, nil
}

// errSSHNotOffered is final, unlike other errors of User.
var errSSHNotOffered = errors.New("no lab offers SSH to this server")

// User returns errSSHNotOffered if the lab is gone or does not offer SSH to the server.
func (u *SSHUsers) User(ctx context.Context, target Target) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.host+"/apis/lab.rootenv.io/v1alpha1/namespaces/"+
		url.PathEscape(target.Namespace)+"/labenvironments/"+url.PathEscape(target.AttemptID), nil)
	if err != nil {
		return "", err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return "", errSSHNotOffered
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("get labenvironment %s: status %d", target.AttemptID, resp.StatusCode)
	}

	var env struct {
		Spec struct {
			Assets []struct {
				Name      string   `json:"name"`
				User      string   `json:"user"`
				Protocols []string `json:"protocols"`
			} `json:"assets"`
		} `json:"spec"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return "", err
	}
	for _, asset := range env.Spec.Assets {
		if asset.Name == target.Asset && slices.Contains(asset.Protocols, "ssh") {
			return cmp.Or(asset.User, defaultSSHUser), nil
		}
	}
	return "", errSSHNotOffered
}
