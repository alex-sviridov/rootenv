package finishedlabs

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeAPI answers lists and watches with the next string from its channel. A watch stays open
// until it gets an empty string.
type fakeAPI struct{ lists, events chan string }

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/apis/lab.rootenv.io/v1alpha1/namespaces/labs/labenvironments" || r.FormValue("fieldSelector") != "spec.finished=true" {
		http.Error(w, "unexpected request", http.StatusBadRequest)
		return
	}
	if r.FormValue("watch") == "" {
		body := <-f.lists
		if body == "" {
			w.WriteHeader(http.StatusInternalServerError)
		}
		_, _ = io.WriteString(w, body)
		return
	}
	if r.FormValue("resourceVersion") != "7" {
		http.Error(w, "unexpected version", http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = http.NewResponseController(w).Flush()
	for {
		select {
		case event := <-f.events:
			if event == "" {
				return
			}
			_, _ = io.WriteString(w, event)
			_ = http.NewResponseController(w).Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func list(names ...string) string {
	items := ""
	for i, name := range names {
		if i > 0 {
			items += ","
		}
		items += `{"metadata":{"name":"` + name + `"}}`
	}
	return `{"metadata":{"resourceVersion":"7"},"items":[` + items + `]}`
}

func event(kind, name string) string {
	return `{"type":"` + kind + `","object":{"metadata":{"name":"` + name + `"}}}` + "\n"
}

func TestWatcher(t *testing.T) {
	api := &fakeAPI{lists: make(chan string, 10), events: make(chan string, 10)}
	srv := httptest.NewServer(api)
	defer srv.Close()
	w := newWatcher(srv.URL+"/", "labs", srv.Client())
	w.retryDelay = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	reported := make(chan string, 10)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.Run(ctx, func(name string) {
			if !w.Finished(name) {
				t.Errorf("%s is reported before Finished knows it", name)
			}
			reported <- name
		})
	}()
	want := func(name string) {
		t.Helper()
		select {
		case got := <-reported:
			if got != name {
				t.Fatalf("got %s, want %s", got, name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s was not reported", name)
		}
	}

	if w.Finished("before") {
		t.Error("finished without an answer")
	}
	api.lists <- "" // an error, and then another try
	api.lists <- list("before")
	want("before")

	api.events <- event("MODIFIED", "before") // already known
	api.events <- event("ADDED", "during")
	want("during")
	api.events <- event("DELETED", "during")
	api.events <- event("ADDED", "marker")
	want("marker")
	if w.Finished("during") {
		t.Error("a deleted lab is still remembered")
	}

	api.events <- "" // the connection is lost, and a lab is finished meanwhile
	api.lists <- list("before", "meanwhile")
	want("meanwhile")
	if w.Finished("marker") || !w.Finished("before") {
		t.Error("the new list was not taken over")
	}

	api.events <- event("ERROR", "")
	api.lists <- list("after")
	want("after")

	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Error("Run does not stop")
	}
}
