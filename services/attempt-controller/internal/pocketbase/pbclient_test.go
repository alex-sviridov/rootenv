package pocketbase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestNewPBClientAuthSuccess(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.token != "tok123" {
		t.Errorf("token = %q", c.token)
	}
}

func TestNewPBClientTLSVerifyRejectsSelfSigned(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()

	if _, err := NewClient(ts.URL, "svc@x.local", "pass", true); err == nil {
		t.Error("expected TLS verification error for self-signed cert")
	}
}

func TestNewPBClientTLSVerifyDisabledAcceptsSelfSigned(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.token != "tok123" {
		t.Errorf("token = %q", c.token)
	}
}

func TestNewPBClientAuthFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	if _, err := NewClient(ts.URL, "svc@x.local", "wrong", true); err == nil {
		t.Error("expected error")
	}
}

func TestListActiveAttempts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	mux.HandleFunc("/api/collections/attempts/records", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "tok123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		filter := r.URL.Query().Get("filter")
		if filter != "(current_state!=desired_state)" {
			t.Errorf("filter = %q", filter)
		}
		if expand := r.URL.Query().Get("expand"); expand != "lab" {
			t.Errorf("expand = %q", expand)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []AttemptRecord{
				{ID: "a1", UserId: "u1", Lab: "rhcsa-lab1", LabName: "RHCSA Lab 1", CurrentState: "provisioned", DesiredState: "provisioned", ExpiresAt: "2026-06-15T12:00:00Z"},
				{ID: "a2", UserId: "u2", Lab: "rhcsa-lab2", LabName: "RHCSA Lab 2", CurrentState: "new", DesiredState: "provisioned", ExpiresAt: "2026-06-15T13:00:00Z"},
			},
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	attempts, err := c.ListActiveAttempts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveAttempts: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("len(attempts) = %d", len(attempts))
	}
	if attempts[0].ID != "a1" || attempts[1].ID != "a2" {
		t.Errorf("attempts = %+v", attempts)
	}
}

func TestListActiveAttemptsReadsAllPages(t *testing.T) {
	const total = attemptsPerPage + 1
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	mux.HandleFunc("/api/collections/attempts/records", func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		perPage, _ := strconv.Atoi(r.URL.Query().Get("perPage"))
		items := []AttemptRecord{}
		for i := (page - 1) * perPage; i < min(page*perPage, total); i++ {
			items = append(items, AttemptRecord{ID: fmt.Sprintf("a%d", i)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	attempts, err := c.ListActiveAttempts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveAttempts: %v", err)
	}
	if len(attempts) != total {
		t.Fatalf("len(attempts) = %d, want %d", len(attempts), total)
	}
	if last := attempts[total-1].ID; last != fmt.Sprintf("a%d", total-1) {
		t.Errorf("last attempt = %s", last)
	}
}

func TestGetAttemptReturnsErrNotFoundOn404(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	mux.HandleFunc("/api/collections/attempts/records/missing", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, err = c.GetAttempt(context.Background(), "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestListActiveAttemptsIncludesLabEnvironment(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok123"})
	})
	mux.HandleFunc("/api/collections/attempts/records", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{
				{
					"id":            "a1",
					"user":          "u1",
					"lab":           "rhcsa-lab1",
					"lab_name":      "RHCSA Lab 1",
					"current_state": "provisioned",
					"desired_state": "provisioned",
					"expires_at":    "2026-06-15T12:00:00Z",
					"expand": map[string]any{
						"lab": map[string]any{
							"environment": map[string]any{
								"duration": 30,
								"assets":   []map[string]any{{"name": "server-0"}},
							},
							"final_check": []map[string]any{{"id": "1"}},
						},
					},
				},
			},
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	attempts, err := c.ListActiveAttempts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveAttempts: %v", err)
	}
	if len(attempts) != 1 {
		t.Fatalf("len(attempts) = %d", len(attempts))
	}
	if attempts[0].Environment.Duration != 30 {
		t.Errorf("environment duration = %v, want 30", attempts[0].Environment.Duration)
	}
	if len(attempts[0].FinalCheck) != 1 {
		t.Errorf("final check = %v", attempts[0].FinalCheck)
	}
}

func TestPatchAttemptSuccess(t *testing.T) {
	var gotBody map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/api/collections/users/auth-with-password", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "tok1"})
	})
	mux.HandleFunc("/api/collections/attempts/records/a1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			t.Errorf("method = %s, want PATCH", r.Method)
		}
		if r.Header.Get("Authorization") == "" {
			t.Error("Authorization header missing")
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "a1"})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c, err := NewClient(ts.URL, "svc@x.local", "pass", true)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if err := c.PatchAttempt(context.Background(), "a1", map[string]any{"current_state": "provisioned"}); err != nil {
		t.Fatalf("PatchAttempt: %v", err)
	}
	if gotBody["current_state"] != "provisioned" {
		t.Errorf("body current_state = %v", gotBody["current_state"])
	}
}

func TestToAttemptNoEnvironment(t *testing.T) {
	rec := AttemptRecord{
		ID:           "a1",
		UserId:       "u1",
		UserName:     "alice",
		Lab:          "rhcsa-lab1",
		DesiredState: "provisioned",
	}
	a, err := rec.ToAttempt()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.ID != "a1" || a.UserID != "u1" || a.UserName != "alice" {
		t.Errorf("attempt = %+v", a)
	}
	if len(a.Environment.Assets) != 0 {
		t.Errorf("expected empty assets, got %v", a.Environment.Assets)
	}
}

func TestToAttemptInvalidEnvironmentJSON(t *testing.T) {
	rec := AttemptRecord{ID: "a1"}
	rec.Expand.Lab.Environment = []byte(`{not valid json`)

	_, err := rec.ToAttempt()
	if err == nil {
		t.Error("expected error for invalid environment JSON")
	}
}

func TestToAttemptEnvironmentParsed(t *testing.T) {
	rec := AttemptRecord{ID: "a1", DesiredState: "provisioned"}
	rec.Expand.Lab.Environment = []byte(`{"duration":60,"assets":[{"name":"server-0","image":"ubuntu","cpu":"200m","memory":"256Mi","disk":"5Gi","setup":"echo hi","protocols":["ssh"]}]}`)

	a, err := rec.ToAttempt()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if a.Environment.Duration != 60 {
		t.Errorf("duration = %d", a.Environment.Duration)
	}
	if len(a.Environment.Assets) != 1 {
		t.Fatalf("len(assets) = %d", len(a.Environment.Assets))
	}
	asset := a.Environment.Assets[0]
	if asset.Name != "server-0" || asset.Image != "ubuntu" || asset.CPU != "200m" ||
		asset.Memory != "256Mi" || asset.Disk != "5Gi" || asset.Setup != "echo hi" {
		t.Errorf("asset = %+v", asset)
	}
	if len(asset.RelayProtocols) != 1 || asset.RelayProtocols[0] != "ssh" {
		t.Errorf("protocols = %v", asset.RelayProtocols)
	}
}

func TestToAttemptParsesExercises(t *testing.T) {
	rec := AttemptRecord{ID: "a1"}
	rec.Expand.Lab.Exercises = []byte(`[{"id":"1.1","description":"d","type":"term","template":"echo hi"}]`)

	a, err := rec.ToAttempt()
	if err != nil {
		t.Fatalf("ToAttempt failed: %v", err)
	}
	if len(a.Exercises) != 1 || a.Exercises[0].ID != "1.1" {
		t.Errorf("Exercises = %+v", a.Exercises)
	}
}
