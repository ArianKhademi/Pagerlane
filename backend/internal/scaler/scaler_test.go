package scaler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeAPIServer serves the apps/v1 deployments scale subresource for one
// deployment, the way the Kubernetes API does.
func fakeAPIServer(t *testing.T, replicas *int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/apps/v1/namespaces/shop/deployments/payment/scale" {
			http.Error(w, `{"kind":"Status","reason":"NotFound"}`, http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPatch:
			if ct := r.Header.Get("Content-Type"); ct != "application/merge-patch+json" {
				t.Errorf("content type %q", ct)
			}
			b, _ := io.ReadAll(r.Body)
			var p struct {
				Spec struct {
					Replicas int `json:"replicas"`
				} `json:"spec"`
			}
			if err := json.Unmarshal(b, &p); err != nil {
				t.Fatal(err)
			}
			*replicas = p.Spec.Replicas
		default:
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "Scale", "spec": map[string]any{"replicas": *replicas}})
	}))
}

func TestKubernetesScale(t *testing.T) {
	n := 2
	srv := fakeAPIServer(t, &n)
	defer srv.Close()
	k := &Kubernetes{APIServer: srv.URL, Namespace: "shop", Token: "tok", Client: srv.Client()}
	ctx := context.Background()
	got, err := k.Replicas(ctx, "payment")
	if err != nil || got != 2 {
		t.Fatalf("Replicas = %d, %v", got, err)
	}
	if err := k.Scale(ctx, "payment", 4); err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("server has %d replicas, want 4", n)
	}
	if err := k.Scale(ctx, "payment", -1); err == nil {
		t.Fatal("negative replicas accepted")
	}
	if _, err := k.Replicas(ctx, "missing"); err == nil {
		t.Fatal("missing deployment did not error")
	}
}

func TestNoneIsUnavailable(t *testing.T) {
	n := None{Reason: "compose"}
	if ok, why := n.Available(); ok || why != "compose" {
		t.Fatalf("Available = %v, %q", ok, why)
	}
	if err := n.Scale(context.Background(), "x", 1); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Scale err = %v", err)
	}
}
