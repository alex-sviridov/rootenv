// Package pbclient checks user access to lab attempts against PocketBase.
package pbclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var (
	ErrUnauthorized = errors.New("invalid or expired token")
	ErrForbidden    = errors.New("attempt not found or owned by another user")
)

type Client struct {
	baseURL string
	http    *http.Client
}

func New(baseURL string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: 5 * time.Second},
	}
}

// Authorize returns the ID of the user the token belongs to, provided that
// this user owns the attempt.
func (c *Client) Authorize(ctx context.Context, token, attemptID string) (string, error) {
	var auth struct {
		Record struct {
			ID string `json:"id"`
		} `json:"record"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/collections/users/auth-refresh", token, ErrUnauthorized, &auth); err != nil {
		return "", err
	}
	if auth.Record.ID == "" {
		return "", errors.New("auth-refresh returned an empty user id")
	}

	var attempt struct {
		User string `json:"user"`
	}
	path := "/api/collections/attempts/records/" + url.PathEscape(attemptID)
	if err := c.do(ctx, http.MethodGet, path, token, ErrForbidden, &attempt); err != nil {
		return "", err
	}
	// PocketBase's viewRule lets service accounts read any attempt, so the
	// owner is compared here as well.
	if attempt.User != auth.Record.ID {
		return "", ErrForbidden
	}
	return auth.Record.ID, nil
}

// do sends a request with the user's token and decodes the response into out.
// It returns denied if PocketBase refuses access.
func (c *Client) do(ctx context.Context, method, path, token string, denied error, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", token)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(resp.Body).Decode(out)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return denied
	default:
		return fmt.Errorf("pocketbase returned status %d for %s", resp.StatusCode, path)
	}
}
