package config

import (
	"encoding/json"
	"testing"
)

// The UI reads meta.links.grafana and meta.links.traces; without JSON tags
// the keys went out capitalised and the Grafana timer page had no link.
func TestLinksJSONKeys(t *testing.T) {
	b, _ := json.Marshal(Links{Grafana: "g", Traces: "t"})
	var m map[string]string
	_ = json.Unmarshal(b, &m)
	if m["grafana"] != "g" || m["traces"] != "t" {
		t.Fatalf("got %s", b)
	}
}
