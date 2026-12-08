package main

import (
	"strings"
	"testing"
	"time"
)

// brief says what changed, what waits on the caller and what it holds, and
// the next look starts from there.
func TestBrief(t *testing.T) {
	s := testBoard(t)
	syncBoard(t, s)
	var out strings.Builder
	if err := brief(&out, s, "claude"); err != nil {
		t.Fatal(err)
	}
	save(t, s, Note{ID: "cap", Title: "Cap on perks", Task: "claimed", Holder: "claude", Until: time.Now().Add(time.Minute), Body: "@claude 50 is fine"},
		Note{ID: "review", Title: "Review the limiter", Task: "ready"})
	out.Reset()
	if err := brief(&out, s, "claude"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"4 changes in 2 notes", "Waiting on you:\n  cap  @claude 50 is fine", "Yours:\n  cap  claimed until", "Ready to take: 1 of 2 open tasks\n  review  Review the limiter"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := brief(&out, s, "claude"); err != nil || !strings.Contains(out.String(), "Nothing changed since you last looked") {
		t.Fatalf("a second look: %v\n%s", err, out.String())
	}
}
