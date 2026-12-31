package pocketbase

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alex-sviridov/rootenv/services/attempt-controller/internal/downstream"
)

var ErrNotFound = errors.New("record not found")

type Client struct {
	baseURL      string
	email        string
	password     string
	httpClient   *http.Client
	streamClient *http.Client

	tokenMu sync.Mutex
	token   string
}

type AttemptRecord struct {
	ID                 string `json:"id"`
	UserId             string `json:"user"`
	UserName           string `json:"userName"`
	Lab                string `json:"lab"`
	LabName            string `json:"lab_name"`
	CurrentState       string `json:"current_state"`
	DesiredState       string `json:"desired_state"`
	ExpiresAt          string `json:"expires_at"`
	DecommissionReason string `json:"-"` // not from PocketBase; set by the controller
	Expand             struct {
		Lab struct {
			Environment json.RawMessage `json:"environment"`
			Exercises   json.RawMessage `json:"exercises"`
			FinalCheck  json.RawMessage `json:"final_check"`
		} `json:"lab"`
	} `json:"expand"`
}

// ToAttempt converts the PocketBase JSON record into the controller's domain
// type. The JSON fields of the lab are parsed here; if parsing fails the
// returned error describes a malformed or missing field.
func (r AttemptRecord) ToAttempt() (downstream.Attempt, error) {
	var env downstream.EnvironmentSpec
	if len(r.Expand.Lab.Environment) > 0 {
		if err := json.Unmarshal(r.Expand.Lab.Environment, &env); err != nil {
			return downstream.Attempt{}, fmt.Errorf("attempt %s: parse environment: %w", r.ID, err)
		}
	}
	var exercises []downstream.Exercise
	if len(r.Expand.Lab.Exercises) > 0 {
		if err := json.Unmarshal(r.Expand.Lab.Exercises, &exercises); err != nil {
			return downstream.Attempt{}, fmt.Errorf("attempt %s: parse exercises: %w", r.ID, err)
		}
	}
	var finalCheck []any
	if len(r.Expand.Lab.FinalCheck) > 0 {
		if err := json.Unmarshal(r.Expand.Lab.FinalCheck, &finalCheck); err != nil {
			return downstream.Attempt{}, fmt.Errorf("attempt %s: parse final_check: %w", r.ID, err)
		}
	}
	return downstream.Attempt{
		ID:           r.ID,
		UserID:       r.UserId,
		UserName:     r.UserName,
		LabID:        r.Lab,
		DesiredState: r.DesiredState,
		Environment:  env,
		Exercises:    exercises,
		FinalCheck:   finalCheck,
	}, nil
}

// attemptsPerPage is set because PocketBase returns only 30 records by default.
const attemptsPerPage = 200

func NewClient(baseURL, email, password string, tlsVerify bool) (*Client, error) {
	transport := &http.Transport{}
	if !tlsVerify {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	c := &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		email:      email,
		password:   password,
		httpClient: &http.Client{Timeout: 10 * time.Second, Transport: transport},
		// No overall timeout: the realtime SSE connection stays open
		// indefinitely, and Client.Timeout would cut off the body read.
		streamClient: &http.Client{Transport: transport},
	}
	if err := c.login(context.Background()); err != nil {
		return nil, err
	}
	return c, nil
}

// login authenticates against PocketBase and stores the new token.
func (c *Client) login(ctx context.Context) error {
	body := fmt.Sprintf(`{"identity":%q,"password":%q}`, c.email, c.password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/collections/users/auth-with-password", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("auth failed: status %d", resp.StatusCode)
	}
	var result struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	if result.Token == "" {
		return fmt.Errorf("auth returned empty token")
	}
	c.tokenMu.Lock()
	c.token = result.Token
	c.tokenMu.Unlock()
	return nil
}

func (c *Client) currentToken() string {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	return c.token
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.currentToken())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) ListActiveAttempts(ctx context.Context) ([]downstream.Attempt, error) {
	query := url.Values{
		"filter":  {"(current_state!=desired_state)"},
		"expand":  {"lab"},
		"sort":    {"id"}, // keeps the pages apart
		"perPage": {strconv.Itoa(attemptsPerPage)},
	}
	var attempts []downstream.Attempt
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		var result struct {
			Items []AttemptRecord `json:"items"`
		}
		if err := c.get(ctx, "/api/collections/attempts/records?"+query.Encode(), &result); err != nil {
			return nil, err
		}
		for _, rec := range result.Items {
			a, err := rec.ToAttempt()
			if err != nil {
				log.Printf("resync: skipping attempt %s: %v", rec.ID, err)
				continue
			}
			attempts = append(attempts, a)
		}
		if len(result.Items) < attemptsPerPage {
			return attempts, nil
		}
	}
}

// GetAttempt fetches a single attempt record with its lab expanded.
// Realtime subscription events don't carry expanded relations, so callers
// that need attempt.expand.lab.environment must re-fetch via this method.
func (c *Client) GetAttempt(ctx context.Context, id string) (AttemptRecord, error) {
	var rec AttemptRecord
	expand := url.QueryEscape("lab")
	if err := c.get(ctx, "/api/collections/attempts/records/"+id+"?expand="+expand, &rec); err != nil {
		return AttemptRecord{}, err
	}
	return rec, nil
}

// PatchAttempt sends a PATCH request to update fields on the given attempt record.
// Only the keys present in patch are sent; omit a key to leave that field unchanged.
func (c *Client) PatchAttempt(ctx context.Context, id string, patch map[string]any) error {
	body, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.baseURL+"/api/collections/attempts/records/"+id, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.currentToken())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("PATCH attempt %s: status %d", id, resp.StatusCode)
	}
	return nil
}
