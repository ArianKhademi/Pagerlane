// Package study builds the counterbalanced task schedule for the usability
// study and exports session timings.
package study

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Tools compared in the study.
const (
	ToolPagerlane = "pagerlane"
	ToolGrafana   = "grafana"
)

// Assignment is one task for one participant.
type Assignment struct {
	Participant  string `json:"participant"`
	TaskPosition int    `json:"task_position"`
	Scenario     string `json:"scenario"`
	Tool         string `json:"tool"`
}

// Plan is the study configuration served to the harness.
type Plan struct {
	Scenarios []config.Scenario `json:"scenarios"`
	Schedule  []Assignment      `json:"schedule"`
}

// WilliamsSequences returns scenario orders from a Williams design: for an
// odd number of conditions, a cyclic Latin square plus its mirror, which
// balances first-order carryover across the full set of 2n sequences. Rows
// alternate between the two squares so that the first k participants are as
// balanced as possible.
func WilliamsSequences(ids []string) [][]string {
	n := len(ids)
	var a, b [][]string
	for r := 0; r < n; r++ {
		row := make([]string, n)
		for c := 0; c < n; c++ {
			row[c] = ids[(r+c)%n]
		}
		a = append(a, row)
		rev := slices.Clone(row)
		slices.Reverse(rev)
		b = append(b, rev)
	}
	if n%2 == 0 {
		// For even n a single Williams square suffices; build it directly.
		var out [][]string
		for r := 0; r < n; r++ {
			row := make([]string, n)
			for c := 0; c < n; c++ {
				var k int
				if c%2 == 0 {
					k = (r + c/2) % n
				} else {
					k = (r - (c+1)/2 + n) % n
				}
				row[c] = ids[k]
			}
			out = append(out, row)
		}
		return out
	}
	var out [][]string
	for i := 0; i < n; i++ {
		out = append(out, a[i], b[i])
	}
	return out
}

// BuildSchedule assigns every participant every scenario once, in a
// Williams-design order. Tools alternate within a participant, and the
// starting tool alternates between participants, so each person uses both
// Pagerlane and the Grafana baseline.
func BuildSchedule(scenarios []config.Scenario, participants int) []Assignment {
	ids := make([]string, len(scenarios))
	for i, s := range scenarios {
		ids[i] = s.ID
	}
	seqs := WilliamsSequences(ids)
	var out []Assignment
	for p := 0; p < participants; p++ {
		seq := seqs[p%len(seqs)]
		for i, sc := range seq {
			tool := ToolPagerlane
			if (p+i)%2 == 1 {
				tool = ToolGrafana
			}
			out = append(out, Assignment{Participant: fmt.Sprintf("P%d", p+1), TaskPosition: i + 1, Scenario: sc, Tool: tool})
		}
	}
	return out
}

// CheckTaskSet enforces the task-set rules: every participant does every
// scenario, so there must be exactly three, at most one of them a flag
// flip, each with a way to inject it.
func CheckTaskSet(scenarios []config.Scenario) error {
	if len(scenarios) != 3 {
		return fmt.Errorf("the study has 3 tasks per participant; %d scenarios are configured", len(scenarios))
	}
	flags := 0
	for _, s := range scenarios {
		if s.Flag != "" {
			flags++
		}
		if s.Flag == "" && s.Inject == "" {
			return fmt.Errorf("scenario %s has neither a flag nor an inject command", s.ID)
		}
	}
	if flags > 1 {
		return fmt.Errorf("at most 1 flag-flip scenario per participant; %d are configured", flags)
	}
	return nil
}

// NewPlan builds the plan for the configured scenarios and 5 participants.
func NewPlan(scenarios []config.Scenario, participants int) *Plan {
	return &Plan{Scenarios: scenarios, Schedule: BuildSchedule(scenarios, participants)}
}

// Validate checks that a session matches the schedule.
func (p *Plan) Validate(participant, scenario, tool string, pos int) error {
	for _, a := range p.Schedule {
		if a.Participant == participant && a.TaskPosition == pos {
			if a.Scenario != scenario || a.Tool != tool {
				return fmt.Errorf("the schedule says %s task %d is scenario %s with %s", participant, pos, a.Scenario, a.Tool)
			}
			return nil
		}
	}
	return fmt.Errorf("no scheduled task %d for participant %q", pos, participant)
}

// CSVHeader is the results template header (docs/study/results-template.csv).
var CSVHeader = []string{"participant", "task_position", "scenario", "tool", "started_at", "submitted_at", "time_to_diagnosis_s", "answer", "correct"}

// CSVRow renders one session. Unfinished sessions have empty times.
func CSVRow(s store.StudySession) []string {
	f := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339Nano)
	}
	secs := ""
	if s.DurationMs != nil {
		secs = strconv.FormatFloat(float64(*s.DurationMs)/1000, 'f', 3, 64)
	}
	return []string{s.Participant, strconv.Itoa(s.TaskPosition), s.Scenario, s.Tool, f(s.StartedAt), f(s.SubmittedAt), secs, s.Answer, ""}
}
