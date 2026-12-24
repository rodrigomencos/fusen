package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A folder holds the notes that name it, on a canvas of its own, takes names
// only of folders that exist, and goes only once it is empty.
func TestFolders(t *testing.T) {
	s := testBoard(t)
	save(t, s, Note{ID: "security", Title: "Security", Kind: "folder"},
		Note{ID: "fix-acl", Title: "Fix the ACL", Folder: "security", Task: "done"},
		Note{ID: "loose", Title: "Loose"})

	notes, layout, err := s.Board("me")
	if err != nil {
		t.Fatal(err)
	}
	if h := notes[2].Holds; h == nil || h.Done != 1 {
		t.Fatalf("security holds %+v, want 1 done", h)
	}
	// Each canvas fills from its own first slot.
	if layout["fix-acl"] != layout["loose"] || layout["security"] == layout["loose"] {
		t.Fatalf("places %v", layout)
	}

	var n Note
	if err := putIn(&n, "Security", notes); err != nil || n.Folder != "security" {
		t.Fatalf("by title: %q, %v", n.Folder, err)
	}
	if err := putIn(&n, "sec", notes); err == nil || !strings.Contains(err.Error(), "The folders are security") {
		t.Fatalf("unknown folder: %v", err)
	}
	if err := putIn(&notes[2], "security", notes); err == nil {
		t.Fatal("a folder went in a folder")
	}
	if err := s.Delete("security"); err == nil || !strings.HasPrefix(err.Error(), "folder_not_empty") {
		t.Fatalf("deleting a folder with a note in it: %v", err)
	}
}

// Agents told to sign with --as put it on every command, the reading ones too.
func TestEveryCommandTakesAs(t *testing.T) {
	t.Chdir(testBoard(t).root())
	for _, cmd := range []string{"ls", "tasks", "inbox"} {
		if err := run([]string{cmd, "--as", "claude"}); err != nil {
			t.Fatalf("fusen %s --as claude: %v", cmd, err)
		}
	}
}

// Tidying leaves no holes where finished tasks were, keeps the order, and says where everything was.
func TestTidy(t *testing.T) {
	s := testBoard(t)
	layout := map[string]Rect{}
	for i := range 40 {
		n := Note{ID: fmt.Sprintf("n%02d", i), Title: "x"}
		if i%2 == 1 {
			n.Task, n.Finished = "done", time.Now()
		}
		save(t, s, n)
		layout[n.ID] = Rect{X: 10, Y: float64(i) * 300, W: 300, H: 220}
	}
	if err := s.SaveLayout(layout); err != nil {
		t.Fatal(err)
	}
	was, err := s.tidy("")
	if err != nil || was["n39"] != layout["n39"] {
		t.Fatalf("it was at %v, %v", was["n39"], err)
	}
	now, err := s.Layout()
	if err != nil {
		t.Fatal(err)
	}
	// 20 open notes make rows of 6, in the order they were in.
	cols := columns(20)
	for i := range 20 {
		if got, want := now[fmt.Sprintf("n%02d", i*2)], (Rect{X: float64(i%cols) * 324, Y: float64(i/cols) * 244, W: 300, H: 220}); got != want {
			t.Errorf("open note %d is at %v, want %v", i, got, want)
		}
	}
	if cols != 6 || columns(1) != 4 || columns(55) != 9 {
		t.Errorf("%d, %d and %d columns", cols, columns(1), columns(55))
	}
}
