// Package scaler changes how many replicas a service runs.
package scaler

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// ErrUnavailable means scaling is not possible in this environment.
var ErrUnavailable = errors.New("scaling is not available in this environment")

// Scaler reads and sets replica counts.
type Scaler interface {
	// Available reports whether scaling works here, with a reason when not.
	Available() (bool, string)
	Replicas(ctx context.Context, service string) (int, error)
	Scale(ctx context.Context, service string, replicas int) error
}

// None is used when no orchestrator API is configured (the docker compose
// demo, where every demo service is a single named container).
type None struct{ Reason string }

// Available implements Scaler.
func (n None) Available() (bool, string) { return false, n.Reason }

// Replicas implements Scaler.
func (None) Replicas(context.Context, string) (int, error) { return 0, ErrUnavailable }

// Scale implements Scaler.
func (None) Scale(context.Context, string, int) error { return ErrUnavailable }

// Kubernetes scales Deployments through the scale subresource of the
// Kubernetes API (apps/v1). The deployment name is the service.name.
type Kubernetes struct {
	APIServer string
	Namespace string
	Token     string
	Client    *http.Client
}

// InClusterKubernetes builds a client from the pod's service account.
func InClusterKubernetes(namespace string) (*Kubernetes, error) {
	tok, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/token")
	if err != nil {
		return nil, err
	}
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" {
		return nil, errors.New("not running in a cluster")
	}
	// The cluster CA should be loaded here in production; see docs/design.md.
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
	return &Kubernetes{APIServer: "https://" + host + ":" + port, Namespace: namespace, Token: strings.TrimSpace(string(tok)), Client: c}, nil
}

// Available implements Scaler.
func (k *Kubernetes) Available() (bool, string) { return true, "" }

func (k *Kubernetes) url(service string) string {
	return fmt.Sprintf("%s/apis/apps/v1/namespaces/%s/deployments/%s/scale", strings.TrimRight(k.APIServer, "/"), k.Namespace, service)
}

func (k *Kubernetes) do(ctx context.Context, method, u string, body []byte, ctype string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if k.Token != "" {
		req.Header.Set("Authorization", "Bearer "+k.Token)
	}
	req.Header.Set("Accept", "application/json")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := k.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("kubernetes: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Replicas implements Scaler.
func (k *Kubernetes) Replicas(ctx context.Context, service string) (int, error) {
	var s struct {
		Spec struct {
			Replicas int `json:"replicas"`
		} `json:"spec"`
	}
	if err := k.do(ctx, http.MethodGet, k.url(service), nil, "", &s); err != nil {
		return 0, err
	}
	return s.Spec.Replicas, nil
}

// Scale implements Scaler.
func (k *Kubernetes) Scale(ctx context.Context, service string, replicas int) error {
	if replicas < 0 {
		return fmt.Errorf("replicas must be 0 or more")
	}
	body, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": replicas}})
	return k.do(ctx, http.MethodPatch, k.url(service), body, "application/merge-patch+json", nil)
}
