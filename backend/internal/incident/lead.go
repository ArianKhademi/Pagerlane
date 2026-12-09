package incident

import (
	"fmt"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Lead is the "Change just before" line of the incident view. Change is
// nil when no related change happened shortly before the anomaly; Note then
// says so in words, and how many other changes were left out and why, so
// the absence is a finding rather than a blank.
type Lead struct {
	Change *store.Change `json:"change,omitempty"`
	Note   string        `json:"note"`
	// Window is how far before the anomaly start a change may be.
	Window string `json:"window"`
}

// LeadChange picks the change to put next to the anomaly. A change
// qualifies only if
//
//   - it happened between window before the anomaly start and one minute
//     after it (the error ratio is sampled, so the detected start can trail
//     the real one slightly), and
//   - it is on the incident's service or on a service the failing traces
//     show it depends on.
//
// Changes made by Pagerlane itself (mitigations) never qualify. Among the
// qualifying changes the latest wins. Changes on other services, on no
// known service, or longer ago stay in the Recent changes list but are not
// offered as the lead: pointing at an unrelated flip is worse than saying
// nothing happened.
func LeadChange(changes []store.Change, service string, affected []AffectedService, anomalyStart time.Time, window time.Duration) Lead {
	related := map[string]bool{service: service != ""}
	for _, a := range affected {
		if a.Relation == "dependency" {
			related[a.ServiceName] = true
		}
	}
	from, to := anomalyStart.Add(-window), anomalyStart.Add(time.Minute)
	l := Lead{Window: window.String()}
	var otherService, outside int
	for i := range changes {
		c := changes[i]
		if c.Source == "pagerlane" {
			continue
		}
		inWindow := !c.At.Before(from) && !c.At.After(to)
		switch {
		case !related[c.ServiceName]:
			if !c.At.After(to) {
				otherService++
			}
		case !inWindow:
			if c.At.Before(from) {
				outside++
			}
		default:
			if l.Change == nil || c.At.After(l.Change.At) {
				l.Change = &c
			}
		}
	}
	if l.Change != nil {
		return l
	}
	l.Note = fmt.Sprintf("No flag flip or deploy on %s or its dependencies in the %s before the anomaly.", orAll(service), shortDur(window))
	if otherService > 0 {
		l.Note += fmt.Sprintf(" %s on other or unmapped services, not shown as the lead.", count(otherService, "change"))
	}
	if outside > 0 {
		l.Note += fmt.Sprintf(" %s earlier than that.", count(outside, "related change"))
	}
	return l
}

func orAll(s string) string {
	if s == "" {
		return "this service"
	}
	return s
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func shortDur(d time.Duration) string {
	if d%time.Hour == 0 {
		if d == time.Hour {
			return "hour"
		}
		return fmt.Sprintf("%d hours", int(d/time.Hour))
	}
	return fmt.Sprintf("%d minutes", int(d/time.Minute))
}
