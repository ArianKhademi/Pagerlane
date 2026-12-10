package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// HTTPBase is shared by the HTTP adapters.
type HTTPBase struct {
	Cfg    Config
	Client *http.Client
}

// Name implements DataSource.
func (b *HTTPBase) Name() string { return b.Cfg.Name }

// Type implements DataSource.
func (b *HTTPBase) Type() string { return b.Cfg.Type }

// Do sends a request to path (relative to the configured URL) and decodes a
// JSON response into out. Non-2xx responses become errors that include the
// first part of the body, so the UI can show what the backend said.
func (b *HTTPBase) Do(ctx context.Context, method, path string, q url.Values, body io.Reader, out any) error {
	u := strings.TrimRight(b.Cfg.URL, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range b.Cfg.Headers {
		req.Header.Set(k, v)
	}
	resp, err := b.Client.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", b.Cfg.Name, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		snippet := string(data)
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return fmt.Errorf("%s %s: HTTP %d: %s", b.Cfg.Name, path, resp.StatusCode, strings.TrimSpace(snippet))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: decode: %w", b.Cfg.Name, path, err)
	}
	return nil
}
