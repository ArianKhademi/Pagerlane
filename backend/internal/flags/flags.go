// Package flags reads and changes feature flags. The demo uses the
// OpenTelemetry Demo's flagd, edited through the flagd-ui HTTP API
// (GET /api/read, POST /api/write), the same API its web UI uses.
package flags

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// Flag is one feature flag.
type Flag struct {
	Key            string   `json:"key"`
	Description    string   `json:"description"`
	DefaultVariant string   `json:"default_variant"`
	Variants       []string `json:"variants"`
	State          string   `json:"state"`
}

// Provider reads and sets flags.
type Provider interface {
	List(ctx context.Context) ([]Flag, error)
	SetDefaultVariant(ctx context.Context, key, variant string) error
}

// FlagdUI talks to flagd-ui.
type FlagdUI struct {
	URL    string
	Client *http.Client
}

func (f *FlagdUI) readRaw(ctx context.Context) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(f.URL, "/")+"/api/read", nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flagd-ui: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("flagd-ui: read returned HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Flags map[string]any `json:"flags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, fmt.Errorf("flagd-ui: decode: %w", err)
	}
	return doc.Flags, nil
}

// ParseFlags converts flagd's flag map into sorted Flags. Exported for tests.
func ParseFlags(raw map[string]any) []Flag {
	out := make([]Flag, 0, len(raw))
	for k, v := range raw {
		m, _ := v.(map[string]any)
		f := Flag{Key: k}
		f.Description, _ = m["description"].(string)
		f.DefaultVariant = currentVariant(m)
		f.State, _ = m["state"].(string)
		if vars, ok := m["variants"].(map[string]any); ok {
			for name := range vars {
				f.Variants = append(f.Variants, name)
			}
			sort.Strings(f.Variants)
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// targetingBranch returns the "if" array of a flag whose targeting is a
// single [condition, matched, unmatched] rule, the shape flagd-ui edits.
func targetingBranch(m map[string]any) ([]any, bool) {
	t, _ := m["targeting"].(map[string]any)
	branch, ok := t["if"].([]any)
	if !ok || len(branch) != 3 {
		return nil, false
	}
	if _, ok := branch[1].(string); !ok {
		return nil, false
	}
	return branch, true
}

// currentVariant is the variant flagd-ui shows and edits for a flag: the
// matched branch of a [condition, matched, unmatched] targeting rule, or
// defaultVariant when there is no such rule. In the OpenTelemetry Demo 3.1.0
// productCatalogFailure has targeting ["product_id == OLJCESPC7Z", "off",
// "off"], so changing defaultVariant has no effect; flagd-ui sets the
// matched branch instead.
func currentVariant(m map[string]any) string {
	if b, ok := targetingBranch(m); ok {
		return b[1].(string)
	}
	v, _ := m["defaultVariant"].(string)
	return v
}

// List implements Provider.
func (f *FlagdUI) List(ctx context.Context) ([]Flag, error) {
	raw, err := f.readRaw(ctx)
	if err != nil {
		return nil, err
	}
	return ParseFlags(raw), nil
}

// SetDefaultVariant implements Provider. It reads the whole flag document,
// changes one flag's variant the way flagd-ui's own dashboard does (the
// matched targeting branch if the flag has one, else defaultVariant) and
// writes the document back.
func (f *FlagdUI) SetDefaultVariant(ctx context.Context, key, variant string) error {
	raw, err := f.readRaw(ctx)
	if err != nil {
		return err
	}
	m, ok := raw[key].(map[string]any)
	if !ok {
		return fmt.Errorf("flagd-ui: unknown flag %q", key)
	}
	vars, _ := m["variants"].(map[string]any)
	if _, ok := vars[variant]; !ok {
		return fmt.Errorf("flagd-ui: flag %q has no variant %q", key, variant)
	}
	if b, ok := targetingBranch(m); ok {
		b[1] = variant
	} else {
		m["defaultVariant"] = variant
	}
	body, _ := json.Marshal(map[string]any{"data": map[string]any{"flags": raw}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(f.URL, "/")+"/api/write", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.Client.Do(req)
	if err != nil {
		return fmt.Errorf("flagd-ui: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return fmt.Errorf("flagd-ui: write returned HTTP %d: %s", resp.StatusCode, b)
	}
	return nil
}
