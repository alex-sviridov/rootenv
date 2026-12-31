package pbclient_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexsviridov/linuxlab/relay/pkg/pbclient"
)

type response struct {
	status int
	body   string
}

func TestAuthorize(t *testing.T) {
	user := response{200, `{"record":{"id":"user1"}}`}
	other := errors.New("any other error")

	tests := []struct {
		name          string
		auth, attempt response
		want          pbclient.Access
		wantErr       error
	}{
		{"owner", user, response{200, `{"user":"user1"}`}, pbclient.Access{UserID: "user1"}, nil},
		{"finished", user, response{200, `{"user":"user1","desired_state":"finished"}`}, pbclient.Access{UserID: "user1", Finished: true}, nil},
		{"another owner", user, response{200, `{"user":"user2"}`}, pbclient.Access{}, pbclient.ErrForbidden},
		{"attempt without owner", user, response{200, `{}`}, pbclient.Access{}, pbclient.ErrForbidden},
		{"attempt not found", user, response{404, `{}`}, pbclient.Access{}, pbclient.ErrForbidden},
		{"attempt forbidden", user, response{403, `{}`}, pbclient.Access{}, pbclient.ErrForbidden},
		{"attempt lookup fails", user, response{500, `{}`}, pbclient.Access{}, other},
		{"attempt is not json", user, response{200, `oops`}, pbclient.Access{}, other},
		{"token rejected", response{401, `{}`}, response{200, `{"user":"user1"}`}, pbclient.Access{}, pbclient.ErrUnauthorized},
		{"token forbidden", response{403, `{}`}, response{200, `{"user":"user1"}`}, pbclient.Access{}, pbclient.ErrUnauthorized},
		{"auth fails", response{500, `{}`}, response{200, `{"user":"user1"}`}, pbclient.Access{}, other},
		{"empty user and owner", response{200, `{}`}, response{200, `{}`}, pbclient.Access{}, other},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			reply := func(resp response) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					if got := r.Header.Get("Authorization"); got != "token" {
						t.Errorf("Authorization = %q, want the user's token", got)
					}
					w.WriteHeader(resp.status)
					_, _ = w.Write([]byte(resp.body))
				}
			}
			mux.Handle("POST /api/collections/users/auth-refresh", reply(tc.auth))
			mux.Handle("GET /api/collections/attempts/records/attempt1", reply(tc.attempt))
			srv := httptest.NewServer(mux)
			defer srv.Close()

			got, err := pbclient.New(srv.URL+"/").Authorize(context.Background(), "token", "attempt1")
			if got != tc.want {
				t.Errorf("access = %+v, want %+v", got, tc.want)
			}
			switch {
			case tc.wantErr == other:
				if err == nil || errors.Is(err, pbclient.ErrForbidden) || errors.Is(err, pbclient.ErrUnauthorized) {
					t.Errorf("err = %v, want a non-access error", err)
				}
			case !errors.Is(err, tc.wantErr):
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestAuthorize_unreachable(t *testing.T) {
	if _, err := pbclient.New("http://127.0.0.1:1").Authorize(context.Background(), "token", "attempt1"); err == nil {
		t.Fatal("want an error when PocketBase is unreachable")
	}
}
