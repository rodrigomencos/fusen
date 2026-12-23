package main

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"
)

// Tests run inside whatever terminal the developer uses, and must not mark its tabs.
func TestMain(m *testing.M) {
	os.Setenv("FUSEN_STATUS", "off")
	os.Exit(m.Run())
}

func TestReport(t *testing.T) {
	got := report{id: "fusen/1", state: "blocked", kind: "question", title: "Cap", msg: "50 or\n100?\x1b\x07"}.String()
	b64 := base64.StdEncoding.EncodeToString
	want := "\x1b]7501;state=blocked:id=fusen/1:app=fusen:kind=question:title=" + b64([]byte("Cap")) + ":msg=" + b64([]byte("50 or 100?")) + "\x1b\\"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := (report{id: "fusen/1", state: "clear", msg: "ignored"}).String(); got != "\x1b]7501;state=clear:id=fusen/1\x1b\\" {
		t.Errorf("clear is %q", got)
	}
	// A cut never splits a character.
	if got := oneLine(strings.Repeat("付", 100), 190); got != strings.Repeat("付", 63) {
		t.Errorf("cut to %d bytes: %q", len(got), got)
	}
}

func TestOutermost(t *testing.T) {
	for _, c := range []struct {
		name, ps string
		top      int
		want     pane
	}{
		{"commands without a terminal", "1 0 ??\n10 1 ??\n20 10 ttys004\n30 20 ttys004\n40 30 ??\n50 40 ??", 0, pane{30, "ttys004"}},
		{"commands in a terminal of their own", "1 0 ?\n20 1 pts/1\n30 20 pts/1\n40 30 pts/7\n50 40 pts/7", 0, pane{30, "pts/1"}},
		{"a server started from a terminal", "10 1 ttys001\n15 10 ??\n20 15 ttys004\n30 20 ttys004\n50 30 ??", 20, pane{30, "ttys004"}},
		{"not under the pane it names", "10 1 ttys001\n50 10 ??", 20, pane{}},
		{"no terminal at all", "1 0 ??\n40 1 ??\n50 40 ??", 0, pane{}},
	} {
		got, ok := outermost(parsePS(c.ps), 50, c.top)
		if ok != (c.want != pane{}) || (ok && got != c.want) {
			t.Errorf("%s: got %v %v, want %v", c.name, got, ok, c.want)
		}
	}
}

func TestConfirm(t *testing.T) {
	t.Setenv("USER", "alex")
	s := testBoard(t)
	save(t, s, Note{ID: "cap", Title: "Cap the perks", Task: "ready"})
	ask := func(n *Note, notes []Note) error {
		if err := claim(n, notes, "claude", time.Minute); err != nil {
			return err
		}
		addReply(n, "claude", "Capped at 50.")
		block(n, "claude", confirmDone, "alex")
		return nil
	}
	n := change(t, s, "cap", ask)
	if !waitsOn(n, "alex") || waitsOn(n, "codex") {
		t.Error("it should wait on the person, and on nobody else")
	}
	if got := question(n, "alex"); got != "Is it completed? Capped at 50." {
		t.Errorf("it asks %q", got)
	}
	if r := s.asking(n); r.kind != "permission" {
		t.Errorf("reported as a %s", r.kind)
	}

	// Not yet: the answer hands it back to the agent.
	n = change(t, s, "cap", func(n *Note, _ []Note) error { return answer(n, "alex", "Badges too.", 0) })
	if n.Task != "claimed" || n.Holder != "claude" || waitsOn(n, "alex") {
		t.Errorf("after not yet: %s held by %q", n.Task, n.Holder)
	}

	// Completed: nothing is left waiting, and what was done stays the last word.
	change(t, s, "cap", ask)
	n = change(t, s, "cap", func(n *Note, _ []Note) error { settle(n, "alex", "done"); return nil })
	if n.Task != "done" || n.Blocked != "" || waitsOn(n, "alex") || lastReply(n.Body) != "Capped at 50." {
		t.Errorf("after completed: %+v", n)
	}
}

// The mark on an agent's tab goes once its task no longer waits, and stays until then.
func TestLower(t *testing.T) {
	s := testBoard(t)
	save(t, s, Note{ID: "asks", Task: "blocked", Holder: "claude"}, Note{ID: "answered", Task: "claimed", Holder: "claude"})
	gone := pane{PID: 1 << 30, TTY: "ttys999"}
	if err := s.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := s.savePanes(map[string]pane{"asks": gone, "answered": gone, "deleted": gone}); err != nil {
		t.Fatal(err)
	}
	if err := s.Sync(); err != nil {
		t.Fatal(err)
	}
	if got := s.panes(); len(got) != 1 || got["asks"] != gone {
		t.Errorf("still marked: %v", got)
	}
}
