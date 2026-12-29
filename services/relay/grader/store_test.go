package grader

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestKubeStore(t *testing.T) {
	const path = "/apis/lab.rootenv.io/v1alpha1/namespaces/rootenv-labs/labenvironments/attempt1"
	var patch, contentType string
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"spec":{"exercises":[{"id":"1.1","type":"term","asset":"main","template":"x","description":"d"}]},"status":{"passedExercises":["1.1"]}}`))
	})
	mux.HandleFunc("PATCH "+path+"/status", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		patch, contentType = string(body), r.Header.Get("Content-Type")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	store := newKubeStore(srv.URL, "rootenv-labs", srv.Client())
	ctx := context.Background()

	tasks, passed, err := store.Load(ctx, "attempt1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []Task{{ID: "1.1", Type: "term", Asset: "main", Template: "x"}}; !reflect.DeepEqual(tasks, want) {
		t.Errorf("tasks = %+v, want %+v", tasks, want)
	}
	if !reflect.DeepEqual(passed, []string{"1.1"}) {
		t.Errorf("passed = %v", passed)
	}

	if err := store.Save(ctx, "attempt1", []string{"1.1", "1.2"}); err != nil {
		t.Fatal(err)
	}
	if want := `{"status":{"passedExercises":["1.1","1.2"]}}`; patch != want {
		t.Errorf("patch = %s, want %s", patch, want)
	}
	if contentType != "application/merge-patch+json" {
		t.Errorf("content type = %q", contentType)
	}

	if _, _, err := store.Load(ctx, "missing"); err == nil {
		t.Error("want an error for a missing LabEnvironment")
	}
}
