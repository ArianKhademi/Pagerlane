package study

import (
	"os"
	"strings"
	"testing"

	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
)

var scenarios = []config.Scenario{{ID: "S1"}, {ID: "S2"}, {ID: "S3"}}

func TestWilliamsSequencesAreBalanced(t *testing.T) {
	seqs := WilliamsSequences([]string{"A", "B", "C"})
	if len(seqs) != 6 {
		t.Fatalf("got %d sequences, want 6 for 3 conditions", len(seqs))
	}
	pos := map[[2]any]int{}
	carry := map[[2]string]int{}
	for _, s := range seqs {
		for i, c := range s {
			pos[[2]any{c, i}]++
			if i > 0 {
				carry[[2]string{s[i-1], c}]++
			}
		}
	}
	for _, c := range []string{"A", "B", "C"} {
		for i := 0; i < 3; i++ {
			if pos[[2]any{c, i}] != 2 {
				t.Errorf("%s at position %d appears %d times, want 2", c, i+1, pos[[2]any{c, i}])
			}
		}
	}
	for k, n := range carry {
		if n != 2 {
			t.Errorf("%s->%s follows %d times, want 2", k[0], k[1], n)
		}
	}
}

func TestEvenWilliamsSquare(t *testing.T) {
	seqs := WilliamsSequences([]string{"A", "B", "C", "D"})
	carry := map[[2]string]int{}
	for _, s := range seqs {
		for i := 1; i < len(s); i++ {
			carry[[2]string{s[i-1], s[i]}]++
		}
	}
	if len(carry) != 12 {
		t.Fatalf("expected every ordered pair once, got %d pairs", len(carry))
	}
	for k, n := range carry {
		if n != 1 {
			t.Errorf("%v appears %d times", k, n)
		}
	}
}

func TestScheduleEveryoneSeesEachScenarioOnceAndUsesBothTools(t *testing.T) {
	sched := BuildSchedule(scenarios, 5)
	if len(sched) != 15 {
		t.Fatalf("len = %d", len(sched))
	}
	per := map[string]map[string]bool{}
	tools := map[string]map[string]bool{}
	for _, a := range sched {
		if per[a.Participant] == nil {
			per[a.Participant], tools[a.Participant] = map[string]bool{}, map[string]bool{}
		}
		if per[a.Participant][a.Scenario] {
			t.Errorf("%s sees %s twice", a.Participant, a.Scenario)
		}
		per[a.Participant][a.Scenario] = true
		tools[a.Participant][a.Tool] = true
	}
	for p, ts := range tools {
		if !ts[ToolPagerlane] || !ts[ToolGrafana] {
			t.Errorf("%s does not use both tools", p)
		}
	}
	plan := NewPlan(scenarios, 5)
	first := sched[0]
	if err := plan.Validate(first.Participant, first.Scenario, first.Tool, first.TaskPosition); err != nil {
		t.Error(err)
	}
	if err := plan.Validate(first.Participant, "S9", first.Tool, first.TaskPosition); err == nil {
		t.Error("wrong scenario accepted")
	}
}

func TestCSVHeaderMatchesTemplate(t *testing.T) {
	b, err := os.ReadFile("../../../docs/study/results-template.csv")
	if err != nil {
		t.Fatal(err)
	}
	first := strings.SplitN(string(b), "\n", 2)[0]
	if got := strings.Join(CSVHeader, ","); strings.TrimSpace(first) != got {
		t.Fatalf("docs/study/results-template.csv header %q != CSVHeader %q", first, got)
	}
}

func TestCheckTaskSet(t *testing.T) {
	flag := config.Scenario{ID: "F", Flag: "paymentFailure", Variant: "50%"}
	r1 := config.Scenario{ID: "R1", Inject: "x"}
	r2 := config.Scenario{ID: "R2", Inject: "y"}
	if err := CheckTaskSet([]config.Scenario{flag, r1, r2}); err != nil {
		t.Errorf("one flag + two others: %v", err)
	}
	if err := CheckTaskSet([]config.Scenario{flag, {ID: "F2", Flag: "a"}, r1}); err == nil {
		t.Error("two flag scenarios must be refused")
	}
	if err := CheckTaskSet([]config.Scenario{flag, r1}); err == nil {
		t.Error("two scenarios must be refused")
	}
	if err := CheckTaskSet([]config.Scenario{flag, r1, {ID: "R3"}}); err == nil {
		t.Error("a scenario without flag or inject must be refused")
	}
}
