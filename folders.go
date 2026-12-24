package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// A folder is a note of kind folder. Its text says what the folder is for,
// and a note goes in it by naming it in its front matter:
//
//	folder: security
//
// A note is in one folder at most, and folders do not go in folders. The top
// of the board shows the folders and the notes in none; a folder opens onto a
// canvas of its own. A note naming a folder that is not there stays at the
// top, so nothing is ever hidden by a typo.

func (n Note) isFolder() bool { return n.Kind == "folder" }

// folderIDs is the set of folders on the board.
func folderIDs(notes []Note) map[string]bool {
	ids := map[string]bool{}
	for _, n := range notes {
		if n.isFolder() {
			ids[n.ID] = true
		}
	}
	return ids
}

// home is the folder a note sits in, or "" for the top of the board.
func home(n Note, folders map[string]bool) string {
	if n.isFolder() || !folders[n.Folder] {
		return ""
	}
	return n.Folder
}

// inFolder lists the notes that name the folder id.
func inFolder(id string, notes []Note) []Note {
	var in []Note
	for _, n := range notes {
		if n.Folder == id && !n.isFolder() {
			in = append(in, n)
		}
	}
	return in
}

// Holds is what a folder holds, counted for whoever is looking.
type Holds struct {
	Notes   int `json:"notes"`             // plain notes
	Open    int `json:"open"`              // tasks still in play
	Done    int `json:"done"`              // tasks done, failed or canceled
	NeedsMe int `json:"needsMe,omitempty"` // notes in it waiting on whoever is looking
}

func holds(id string, notes []Note, me string) *Holds {
	h := &Holds{}
	for _, n := range inFolder(id, notes) {
		switch {
		case n.Task == "":
			h.Notes++
		case n.finished():
			h.Done++
		default:
			h.Open++
		}
		if waitsOn(n, me) {
			h.NeedsMe++
		}
	}
	return h
}

func (h *Holds) String() string {
	if h == nil {
		return ""
	}
	var parts []string
	count := func(k int, one, many string) {
		if k == 1 {
			parts = append(parts, "1 "+one)
		} else if k > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", k, many))
		}
	}
	count(h.NeedsMe, "needs you", "need you")
	count(h.Open, "open", "open")
	count(h.Notes, "note", "notes")
	count(h.Done, "done", "done")
	if len(parts) == 0 {
		return "empty"
	}
	return strings.Join(parts, ", ")
}

// findFolder resolves what someone called a folder, by id or by title, to the
// folder. An unknown name fails and lists the folders there are, so a typo
// does not quietly start a near-duplicate.
func findFolder(name string, notes []Note) (Note, error) {
	name = strings.TrimSuffix(strings.TrimSpace(name), "/")
	var ids []string
	for _, n := range notes {
		if !n.isFolder() {
			continue
		}
		if n.ID == name || n.ID == slug(name) || strings.EqualFold(n.Title, name) {
			return n, nil
		}
		ids = append(ids, n.ID)
	}
	if len(ids) == 0 {
		return Note{}, fmt.Errorf("no_folder: there are no folders yet (fusen mkdir %q makes one)", name)
	}
	return Note{}, fmt.Errorf("no_folder: no folder %q. The folders are %s. Use one of them, or make a new one with fusen mkdir", name, strings.Join(ids, ", "))
}

// putIn puts a note in the folder name resolves to, or at the top of the
// board when name is "" or "/".
func putIn(n *Note, name string, notes []Note) error {
	if name == "" || name == "/" {
		n.Folder = ""
		return nil
	}
	if n.isFolder() {
		return fmt.Errorf("folders_do_not_nest: %s is a folder, and folders do not go in folders", n.ID)
	}
	f, err := findFolder(name, notes)
	if err != nil {
		return err
	}
	n.Folder = f.ID
	return nil
}

// defaultFolder is the folder new notes and claims go to: --folder, else
// $FUSEN_FOLDER. A bare --folder "" means the top of the board.
func defaultFolder(a args) string {
	if a.has("folder") {
		return a.get("folder")
	}
	return os.Getenv("FUSEN_FOLDER")
}

func cmdMkdir(a args) error {
	if err := a.allow("as", "label", "color"); err != nil {
		return err
	}
	if len(a.pos) < 1 || len(a.pos) > 2 {
		return errors.New("usage: fusen mkdir <title> [body|-]")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	notes, err := s.List()
	if err != nil {
		return err
	}
	if f, err := findFolder(a.pos[0], notes); err == nil {
		return fmt.Errorf("folder_exists: %s is already a folder (%s)", f.ID, f.Title)
	}
	n := Note{Title: a.pos[0], Kind: "folder", By: author(a.get("as")), Labels: a.flags["label"], Color: a.get("color"), Created: time.Now()}
	if len(a.pos) == 2 {
		if n.Body, err = readBody(a.pos[1]); err != nil {
			return err
		}
	}
	if n.ID, err = s.NewID(n.Title); err != nil {
		return err
	}
	if _, err := s.Save(n); err != nil {
		return err
	}
	fmt.Println(n.ID)
	return nil
}

// cmdTidy lays out one canvas afresh, in rows of four in reading order,
// folders first, each note keeping its size. Moving notes into folders
// leaves holes where they were; this closes them.
func cmdTidy(a args) error {
	if err := a.allow(); err != nil {
		return err
	}
	if len(a.pos) > 1 {
		return errors.New("usage: fusen tidy [<folder>]")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	in := ""
	if len(a.pos) == 1 {
		notes, err := s.List()
		if err != nil {
			return err
		}
		f, err := findFolder(a.pos[0], notes)
		if err != nil {
			return err
		}
		in = f.ID
	}
	was, err := s.tidy(in)
	if err != nil {
		return err
	}
	fmt.Printf("tidied %d notes\n", len(was))
	return nil
}

// tidy lays out the top of the board, or a folder, in rows again: folders
// first, then what is open in the order it was, then the finished tasks, which
// leave the canvas and would leave holes among the rest. It returns where the
// notes were.
func (s Store) tidy(in string) (map[string]Rect, error) {
	notes, layout, err := s.Board(author(""))
	if err != nil {
		return nil, err
	}
	folders, open, was := folderIDs(notes), 0, map[string]Rect{}
	notes = slices.DeleteFunc(notes, func(n Note) bool { return home(n, folders) != in })
	for _, n := range notes {
		was[n.ID] = layout[n.ID]
		if !n.finished() {
			open++
		}
	}
	slices.SortStableFunc(notes, func(x, y Note) int {
		a, b := layout[x.ID], layout[y.ID]
		return cmp.Or(cmp.Compare(boolInt(y.isFolder()), boolInt(x.isFolder())), cmp.Compare(boolInt(x.finished()), boolInt(y.finished())),
			cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X))
	})
	const gap = 24
	cols := columns(open)
	var x, y, rowH float64
	for i, n := range notes {
		if i > 0 && i%cols == 0 {
			x, y, rowH = 0, y+rowH+gap, 0
		}
		r := layout[n.ID]
		r.X, r.Y = x, y
		layout[n.ID] = r
		x, rowH = x+r.W+gap, max(rowH, r.H)
	}
	return was, s.SaveLayout(layout)
}

// cmdMove puts notes in a folder, or back at the top of the board with "/".
// --label moves every note carrying the label, which is how a board that
// grouped its notes by label moves to folders.
func cmdMove(a args) error {
	if err := a.allow("as", "label"); err != nil {
		return err
	}
	if len(a.pos) < 2 && !(a.has("label") && len(a.pos) == 1) {
		return errors.New("usage: fusen mv <id>... <folder|/>, or fusen mv --label L <folder|/>")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	ids, dest, who := a.pos[:len(a.pos)-1], a.pos[len(a.pos)-1], author(a.get("as"))
	if a.has("label") {
		notes, err := s.List()
		if err != nil {
			return err
		}
		for _, n := range notes {
			if slices.Contains(n.Labels, a.get("label")) && !n.isFolder() && !slices.Contains(ids, n.ID) {
				ids = append(ids, n.ID)
			}
		}
	}
	where, moved, stayed := "the top of the board", []string{}, []string{}
	for _, id := range ids {
		var was string
		n, err := s.change(id, func(n *Note, notes []Note) error {
			was = n.Folder
			if err := putIn(n, dest, notes); err != nil {
				return err
			}
			n.By = who
			return nil
		})
		if err != nil {
			return err
		}
		if n.Folder != "" {
			where = n.Folder
		}
		if n.Folder == was {
			stayed = append(stayed, id)
		} else {
			moved = append(moved, id)
		}
	}
	if err := s.unplace(moved...); err != nil {
		return err
	}
	fmt.Printf("moved %d to %s\n", len(moved), where)
	if len(stayed) > 0 {
		fmt.Println("already there:", strings.Join(stayed, ", "))
	}
	return nil
}
