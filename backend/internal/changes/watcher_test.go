package changes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

type fakeFlags struct{ fs []flags.Flag }

func (f *fakeFlags) List(context.Context) ([]flags.Flag, error) { return f.fs, nil }
func (f *fakeFlags) SetDefaultVariant(_ context.Context, key, v string) error {
	for i := range f.fs {
		if f.fs[i].Key == key {
			f.fs[i].DefaultVariant = v
		}
	}
	return nil
}

func newWatcher(st store.Store, ff *fakeFlags, now *time.Time) *Watcher {
	return &Watcher{Store: st, Flags: ff, FlagServices: map[string][]string{"paymentFailure": {"payment"}},
		Now: func() time.Time { return *now }}
}

func TestFlagFlipRecorded(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ff := &fakeFlags{fs: []flags.Flag{{Key: "paymentFailure", DefaultVariant: "off"}}}
	w := newWatcher(st, ff, &now)
	w.Tick(ctx)
	if cs, _ := st.ListChanges(ctx, now.Add(-time.Hour), now.Add(time.Hour)); len(cs) != 0 {
		t.Fatalf("first poll with flag off recorded %d changes", len(cs))
	}
	ff.fs[0].DefaultVariant = "50%"
	now = now.Add(time.Minute)
	w.Tick(ctx)
	cs, _ := st.ListChanges(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if len(cs) != 1 || cs[0].ServiceName != "payment" || !strings.Contains(cs[0].Summary, `from "off" to "50%"`) {
		t.Fatalf("got %+v", cs)
	}
}

func TestFlagAlreadyOnAtStartRecordedOnce(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ff := &fakeFlags{fs: []flags.Flag{{Key: "paymentFailure", DefaultVariant: "50%"}, {Key: "cartFailure", DefaultVariant: "off"}}}
	newWatcher(st, ff, &now).Tick(ctx)
	cs, _ := st.ListChanges(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if len(cs) != 1 || !strings.Contains(cs[0].Summary, "unknown") || cs[0].Data["flip_time_known"] != false {
		t.Fatalf("got %+v", cs)
	}
	// A restart (new watcher) with the flag still on adds nothing.
	now = now.Add(time.Minute)
	newWatcher(st, ff, &now).Tick(ctx)
	if cs, _ := st.ListChanges(ctx, now.Add(-time.Hour), now.Add(time.Hour)); len(cs) != 1 {
		t.Fatalf("restart duplicated the change: %d", len(cs))
	}
}

func TestFlipByPagerlaneNotDuplicated(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	ff := &fakeFlags{fs: []flags.Flag{{Key: "paymentFailure", DefaultVariant: "off"}}}
	w := newWatcher(st, ff, &now)
	w.Interval = 10 * time.Second
	w.Tick(ctx)
	ff.fs[0].DefaultVariant = "50%"
	now = now.Add(time.Minute)
	w.Tick(ctx) // recorded: off -> 50%
	// Pagerlane rolls it back and records its own change.
	now = now.Add(time.Minute)
	ff.fs[0].DefaultVariant = "off"
	if _, err := st.AddChange(ctx, store.Change{At: now, Kind: "flag", Source: "pagerlane", Summary: "rollback",
		Data: map[string]any{"flag": "paymentFailure", "to": "off"}}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Second)
	w.Tick(ctx)
	cs, _ := st.ListChanges(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if len(cs) != 2 {
		t.Fatalf("want the flagd flip and Pagerlane's rollback only, got %d: %+v", len(cs), cs)
	}
}
