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

var errNoLab = errors.New("the lab does not exist")

// LabEnvironments reads the LabEnvironment of an attempt.
type LabEnvironments struct {
	host   string
	client *http.Client
}

// NewLabEnvironments uses the in-cluster ServiceAccount.
func NewLabEnvironments() (*LabEnvironments, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	cfg.Timeout = 5 * time.Second
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	return &LabEnvironments{host: strings.TrimRight(cfg.Host, "/"), client: client}, nil
}

type labEnvironment struct {
	Spec struct {
		Assets []struct {
			Name      string   `json:"name"`
			Type      string   `json:"type"`
			User      string   `json:"user"`
			Protocols []string `json:"protocols"`
		} `json:"assets"`
		Exercises  []exercise `json:"exercises"`
		FinalCheck []struct {
			ID      string        `json:"id"`
			Scripts []finalScript `json:"scripts"`
		} `json:"finalCheck"`
		Finished bool `json:"finished"`
	} `json:"spec"`
	Status struct {
		Assets []struct {
			Name  string `json:"name"`
			Phase string `json:"phase"`
			Ready bool   `json:"ready"`
		} `json:"assets"`
		PassedExercises []string `json:"passedExercises"`
	} `json:"status"`
}

type exercise struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Asset    string `json:"asset"`
	Path     string `json:"path"`
	Template string `json:"template"`
}

type finalScript struct {
	Asset  string `json:"asset"`
	Script string `json:"script"`
}

// get returns errNoLab if the lab is gone.
func (l *LabEnvironments) get(ctx context.Context, namespace, attemptID string) (*labEnvironment, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.host+"/apis/lab.rootenv.io/v1alpha1/namespaces/"+
		url.PathEscape(namespace)+"/labenvironments/"+url.PathEscape(attemptID), nil)
	if err != nil {
		return nil, err
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNoLab
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get labenvironment %s: status %d", attemptID, resp.StatusCode)
	}
	var env labEnvironment
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, err
	}
	return &env, nil
}

// errSSHNotOffered is final, unlike other errors of SSHUser.
var errSSHNotOffered = errors.New("no lab offers SSH to this server")

// SSHUser returns who logs in to a server, or errSSHNotOffered if the lab is gone or does not
// offer SSH to the server.
func (l *LabEnvironments) SSHUser(ctx context.Context, target Target) (string, error) {
	env, err := l.get(ctx, target.Namespace, target.AttemptID)
	if errors.Is(err, errNoLab) {
		return "", errSSHNotOffered
	}
	if err != nil {
		return "", err
	}
	for _, asset := range env.Spec.Assets {
		if asset.Name == target.Asset && slices.Contains(asset.Protocols, "ssh") {
			return cmp.Or(asset.User, defaultSSHUser), nil
		}
	}
	return "", errSSHNotOffered
}
