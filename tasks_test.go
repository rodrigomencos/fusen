package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// testBoard makes an empty board in a temporary directory.
func testBoard(t *testing.T) Store {
	t.Helper()
	s, err := initBoard(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func save(t *testing.T, s Store, notes ...Note) {
	t.Helper()
	for _, n := range notes {
		if _, err := s.Save(n); err != nil {
			t.Fatal(err)
		}
	}
}

func change(t *testing.T, s Store, id string, fn func(n *Note, notes []Note) error) Note {
	t.Helper()
	n, err := s.change(id, fn)
	if err != nil {
		t.Fatalf("change %s: %v", id, err)
	}
	return n
}

// stateOf is a task's state as everyone sees it right now.
func stateOf(t *testing.T, s Store, id string) string {
	t.Helper()
	notes, _, err := s.Board("")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		if n.ID == id {
			return n.State
		}
	}
	t.Fatalf("no note %s", id)
	return ""
}

func wantErr(t *testing.T, err error, prefix string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Fatalf("got error %v, want one starting with %s", err, prefix)
	}
}

func TestCancel(t *testing.T) {
	s := testBoard(t)
	save(t, s,
		Note{ID: "schema", Title: "Write the migration", Task: "ready"},
		Note{ID: "deploy", Title: "Deploy it", Task: "ready", Needs: []string{"schema"}},
	)
	change(t, s, "schema", func(n *Note, notes []Note) error { return claim(n, notes, "codex", time.Minute) })

	// The person calls it off while codex holds it.
	n := change(t, s, "schema", func(n *Note, _ []Note) error { return cancel(n, "alex") })
	if got := stateOf(t, s, "schema"); got != "canceled" {
		t.Fatalf("state %q, want canceled", got)
	}
	if !n.finished() || n.Holder != "" || n.Finished.IsZero() || n.By != "alex" {
		t.Fatalf("canceled task reads %+v", n)
	}

	// Codex hears it the next time it renews or settles.
	_, err := s.change("schema", func(n *Note, _ []Note) error { return renew(n, "codex", time.Minute) })
	wantErr(t, err, "task_canceled")
	_, err = s.change("schema", func(n *Note, notes []Note) error { return held(n, notes, "codex") })
	wantErr(t, err, "task_canceled")

	// Nothing that needs it can start, and the board can say which tasks those are.
	if got := stateOf(t, s, "deploy"); got != "waiting" {
		t.Fatalf("dependent state %q, want waiting", got)
	}
	notes, _ := s.List()
	if deps := dependents("schema", notes); len(deps) != 1 || deps[0].ID != "deploy" {
		t.Fatalf("dependents %v, want [deploy]", deps)
	}

	// It cannot be canceled twice, and reopening puts it back in the queue.
	_, err = s.change("schema", func(n *Note, _ []Note) error { return cancel(n, "alex") })
	wantErr(t, err, "task_canceled")
	n = change(t, s, "schema", func(n *Note, _ []Note) error { settle(n, "alex", "ready"); return nil })
	if got := stateOf(t, s, "schema"); got != "ready" || !n.Finished.IsZero() {
		t.Fatalf("reopened task is %q with finished %v", got, n.Finished)
	}
}

// Writing to a task you hold keeps the claim; someone else's reply does not.
func TestHolderWriteRenews(t *testing.T) {
	s := testBoard(t)
	almost := time.Now().Add(time.Second)
	save(t, s, Note{ID: "fix", Title: "Fix it", Task: "claimed", Holder: "codex", Until: almost})
	n := change(t, s, "fix", func(n *Note, _ []Note) error { addReply(n, "alex", "how is it going?"); keep(n, "alex"); return nil })
	if !n.Until.Equal(almost.Truncate(time.Second)) {
		t.Fatalf("someone else's reply moved the lease to %v", n.Until)
	}
	n = change(t, s, "fix", func(n *Note, _ []Note) error { addReply(n, "codex", "halfway"); keep(n, "codex"); return nil })
	if n.Until.Before(time.Now().Add(defaultLease - time.Minute)) {
		t.Fatalf("the holder's reply left the lease at %v", n.Until)
	}
}

func TestCancelPlainNote(t *testing.T) {
	s := testBoard(t)
	save(t, s, Note{ID: "idea", Title: "An idea"})
	_, err := s.change("idea", func(n *Note, _ []Note) error { return cancel(n, "alex") })
	wantErr(t, err, "not_a_task")
}

func TestNewestReplies(t *testing.T) {
	n := Note{Body: "What done looks like."}
	for _, text := range []string{"one", "two", "three"} {
		addReply(&n, "codex", text)
	}
	short, out := newestReplies(n.Body, 1)
	if out != 2 || !strings.HasPrefix(short, "What done looks like.\n\n**codex**") || !strings.HasSuffix(short, "three") || strings.Contains(short, "two") {
		t.Fatalf("left out %d:\n%s", out, short)
	}
	if short, out := newestReplies(n.Body, 0); out != 3 || short != "What done looks like." {
		t.Fatalf("--last 0 left out %d: %q", out, short)
	}
	if short, out := newestReplies(n.Body, 5); out != 0 || short != n.Body {
		t.Fatalf("a short thread was cut: %d", out)
	}
}

func TestPickTasks(t *testing.T) {
	now := time.Now()
	notes := []Note{
		{ID: "idea", Title: "Just a note"},
		{ID: "old", State: "ready", Created: now.Add(-3 * time.Hour), Labels: []string{"db"}},
		{ID: "new", State: "ready", Created: now.Add(-time.Hour), For: "codex", Labels: []string{"db", "api"}},
		{ID: "held", State: "claimed", Holder: "claude", Created: now.Add(-2 * time.Hour)},
		{ID: "asks", State: "blocked", Holder: "claude", Created: now.Add(-4 * time.Hour), For: "codex"},
		{ID: "shipped", State: "done", Task: "done", Finished: now.Add(-time.Minute)},
		{ID: "dropped", State: "canceled", Task: "canceled", Finished: now.Add(-time.Hour)},
	}
	cases := map[string][]string{
		"":                              {"asks", "old", "held", "new"},
		"--all":                         {"asks", "old", "held", "new", "shipped", "dropped"},
		"--done":                        {"shipped", "dropped"},
		"--state blocked":               {"asks"},
		"--state ready --state claimed": {"old", "held", "new"},
		"--state canceled":              {"dropped"},
		"--for codex":                   {"asks", "new"},
		"--label db":                    {"old", "new"},
		"--label db --label api":        {"new"},
		"--for codex --label db":        {"new"},
	}
	for flags, want := range cases {
		a, err := parseArgs(strings.Fields(flags))
		if err != nil {
			t.Fatal(err)
		}
		tasks, err := pickTasks(notes, a)
		if err != nil {
			t.Fatalf("%q: %v", flags, err)
		}
		var got []string
		for _, n := range tasks {
			got = append(got, n.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("fusen tasks %s: got %v, want %v", flags, got, want)
		}
	}
	a, _ := parseArgs([]string{"--state", "stuck"})
	if _, err := pickTasks(notes, a); err == nil {
		t.Error("--state stuck was accepted")
	}
}

// Work that was finished before it was written down goes on the board done.
func TestAddDone(t *testing.T) {
	s := testBoard(t)
	t.Chdir(s.root())
	if err := run([]string{"add", "Fix the flaky test", "Pinned the clock.", "--done", "--as", "codex"}); err != nil {
		t.Fatal(err)
	}
	n, err := s.Get("fix-the-flaky-test")
	if err != nil || n.Task != "done" || n.By != "codex" || n.Finished.IsZero() || n.Holder != "" {
		t.Fatalf("got %+v, %v", n, err)
	}
}
