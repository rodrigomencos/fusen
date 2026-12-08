package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

// The board keeps what a command took away: a note that was removed, and the
// text an edit replaced. A board is often not in git, and several agents
// write to it, so a wrong rm, or an edit made from a read that had gone
// stale, would otherwise lose someone's work for good. Copies live under
// .local/trash for a month, and fusen restore brings the newest one back.

const trashKept = 30 * 24 * time.Hour

func (s Store) trashDir() string { return s.local("trash") }

// trash keeps a copy of the note as it reads now.
func (s Store) trash(id string) error {
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.trashDir(), 0o755); err != nil {
		return err
	}
	// Old copies go as new ones come, so the trash needs no command of its own.
	if entries, err := os.ReadDir(s.trashDir()); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > trashKept {
				os.Remove(filepath.Join(s.trashDir(), e.Name()))
			}
		}
	}
	// The time sorts the copies of one note, oldest first.
	name := fmt.Sprintf("%s~%s.md", id, time.Now().UTC().Format("20060102T150405.000000000"))
	return writeAtomic(filepath.Join(s.trashDir(), name), data)
}

// kept is a copy in the trash.
type kept struct {
	ID   string
	At   time.Time
	path string
}

// keptCopies lists what the trash holds, the newest first.
func (s Store) keptCopies() ([]kept, error) {
	entries, err := os.ReadDir(s.trashDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var all []kept
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".md")
		i := strings.LastIndex(name, "~")
		if !ok || i < 0 {
			continue
		}
		at, err := time.Parse("20060102T150405.000000000", name[i+1:])
		if err != nil {
			continue
		}
		all = append(all, kept{ID: name[:i], At: at, path: filepath.Join(s.trashDir(), e.Name())})
	}
	slices.SortFunc(all, func(a, b kept) int { return b.At.Compare(a.At) })
	return all, nil
}

// restore puts the newest kept copy of a note back. If the note is there, its
// present text is kept in turn, so restoring again undoes the restore.
func (s Store) restore(id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid note id %q", id)
	}
	return s.locked(func() error {
		all, err := s.keptCopies()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(k kept) bool { return k.ID == id })
		if i < 0 {
			return fmt.Errorf("nothing_kept: nothing was kept for %s (fusen restore lists what was)", id)
		}
		data, err := os.ReadFile(all[i].path)
		if err != nil {
			return err
		}
		if exists(s.path(id)) {
			if err := s.trash(id); err != nil {
				return err
			}
		}
		if err := writeAtomic(s.path(id), data); err != nil {
			return err
		}
		return os.Remove(all[i].path)
	})
}

func cmdRestore(a args) error {
	if err := a.allow("as"); err != nil {
		return err
	}
	if len(a.pos) > 1 {
		return errors.New("usage: fusen restore [<id>]")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	if len(a.pos) == 1 {
		was := exists(s.path(a.pos[0]))
		if err := s.restore(a.pos[0]); err != nil {
			return err
		}
		if was {
			fmt.Printf("%s reads as it did before its last edit (fusen restore %s again undoes this)\n", a.pos[0], a.pos[0])
		} else {
			fmt.Printf("%s is back on the board\n", a.pos[0])
		}
		return nil
	}
	all, err := s.keptCopies()
	if err != nil {
		return err
	}
	if len(all) == 0 {
		fmt.Println("nothing was removed or replaced in the last month")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tKEPT\tWHAT\tTITLE")
	seen := map[string]bool{}
	for _, k := range all {
		// restore takes the newest copy of a note, so that is the one to show.
		if seen[k.ID] {
			continue
		}
		seen[k.ID] = true
		what := "the note, removed since"
		if exists(s.path(k.ID)) {
			what = "its text before an edit"
		}
		data, _ := os.ReadFile(k.path)
		n := parseNote(k.ID, data)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", k.ID, ago(k.At), what, n.Title)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Println("\nfusen restore <id> brings one back")
	return nil
}
