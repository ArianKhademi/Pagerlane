// Package live fans out incident events to every open browser over
// Server-Sent Events.
package live

import (
	"sync"
)

// Event is pushed to subscribers. Type is one of "timeline", "incident",
// "roles" or "presence".
type Event struct {
	Type       string `json:"type"`
	IncidentID int64  `json:"incident_id"`
	Payload    any    `json:"payload"`
}

// Hub keeps subscribers per incident. Slow subscribers drop events rather
// than block publishers; the browser refetches on reconnect.
type Hub struct {
	mu   sync.Mutex
	subs map[int64]map[chan Event]string
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subs: map[int64]map[chan Event]string{}} }

// Subscribe registers a viewer and returns its channel and an unsubscribe
// function.
func (h *Hub) Subscribe(incidentID int64, viewer string) (<-chan Event, func()) {
	ch := make(chan Event, 64)
	h.mu.Lock()
	if h.subs[incidentID] == nil {
		h.subs[incidentID] = map[chan Event]string{}
	}
	h.subs[incidentID][ch] = viewer
	h.mu.Unlock()
	h.Publish(Event{Type: "presence", IncidentID: incidentID, Payload: h.Viewers(incidentID)})
	return ch, func() {
		h.mu.Lock()
		if _, ok := h.subs[incidentID][ch]; ok {
			delete(h.subs[incidentID], ch)
			close(ch)
		}
		h.mu.Unlock()
		h.Publish(Event{Type: "presence", IncidentID: incidentID, Payload: h.Viewers(incidentID)})
	}
}

// Viewers lists the distinct viewer names on an incident.
func (h *Hub) Viewers(incidentID int64) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[string]bool{}
	out := []string{}
	for _, v := range h.subs[incidentID] {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Publish sends an event to every subscriber of its incident.
func (h *Hub) Publish(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[ev.IncidentID] {
		select {
		case ch <- ev:
		default:
		}
	}
}
