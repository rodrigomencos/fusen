package main

import (
	"testing"
)

// What rm takes away comes back, and restoring a note that is there swaps
// it with its kept copy, so a restore can be undone.
func TestRestore(t *testing.T) {
	s := testBoard(t)
	save(t, s, Note{ID: "how-to", Title: "Deploy", Body: "make deploy"})
	if err := s.Delete("how-to"); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.restore("other"), "nothing_kept")
	if err := s.restore("how-to"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Get("how-to"); err != nil || n.Body != "make deploy" {
		t.Fatalf("restored note reads %q, %v", n.Body, err)
	}
	wantErr(t, s.restore("how-to"), "nothing_kept")

	if err := s.trash("how-to"); err != nil {
		t.Fatal(err)
	}
	save(t, s, Note{ID: "how-to", Title: "Deploy", Body: "rewritten"})
	for _, want := range []string{"make deploy", "rewritten"} {
		if err := s.restore("how-to"); err != nil {
			t.Fatal(err)
		}
		if n, _ := s.Get("how-to"); n.Body != want {
			t.Fatalf("got %q, want %q", n.Body, want)
		}
	}
}
