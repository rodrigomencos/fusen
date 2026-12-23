package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// brief is the one look an agent takes when it starts: what changed since it
// last looked, what waits on it, the tasks it holds, what is ready to take and
// the folders. It says the same as log --new, inbox, tasks and ls together,
// in a few lines however large the board is.

const briefRows = 8 // the most lines any one part shows

func cmdBrief(a args) error {
	if err := a.allow("as"); err != nil {
		return err
	}
	if len(a.pos) > 0 {
		return fmt.Errorf("usage: fusen brief")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	return brief(os.Stdout, s, author(a.get("as")))
}

func brief(w io.Writer, s Store, who string) error {
	if err := s.Sync(); err != nil {
		return err
	}
	notes, _, err := s.Board(who)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s board, as %s\n", filepath.Base(s.root()), who)

	// What changed, one line per note, the latest first.
	after, known := s.bookmark(who)
	events, err := s.Events(after, false)
	if err != nil {
		return err
	}
	if err := s.setBookmark(who, s.Cursor()); err != nil {
		return err
	}
	switch {
	case !known:
		// A first look has nothing to compare with, and the board itself is the news.
	case len(events) == 0:
		fmt.Fprintln(w, "\nNothing changed since you last looked.")
	default:
		news := newsByNote(events)
		fmt.Fprintf(w, "\nSince you last looked: %s in %s\n", plural(len(events), "change", "changes"), plural(len(news), "note", "notes"))
		for i, line := range news {
			if i == briefRows {
				fmt.Fprintf(w, "  and %d more: fusen log --after %d\n", len(news)-i, after)
				break
			}
			fmt.Fprintln(w, "  "+line)
		}
	}

	var asked, mine, ready []Note
	open := 0
	for _, n := range notes {
		if n.NeedsMe {
			asked = append(asked, n)
		}
		if n.State == "" || n.finished() {
			continue
		}
		open++
		held := strings.EqualFold(n.Holder, who) && (n.Task == "claimed" || n.Task == "blocked")
		switch {
		case held, n.State == "ready" && strings.EqualFold(n.For, who):
			mine = append(mine, n)
		case n.State == "ready" && n.For == "":
			ready = append(ready, n)
		}
	}
	if len(asked) > 0 {
		fmt.Fprintln(w, "\nWaiting on you:")
		briefList(w, asked, "fusen inbox", func(n Note) string {
			return briefCut(question(n, who), 120)
		})
	}
	if len(mine) > 0 {
		fmt.Fprintln(w, "\nYours:")
		briefList(w, mine, "fusen tasks", func(n Note) string {
			if fresh := s.unread(who, n); len(fresh) > 0 && n.State != "ready" && n.State != "waiting" {
				return stateText(n) + ", " + plural(len(fresh), "reply", "replies") + " you have not read: fusen read " + n.ID
			}
			switch {
			case n.State == "ready" && n.Task == "claimed":
				return "your claim ran out, claim it again to go on"
			case n.State == "waiting" && n.Task == "claimed":
				return "your claim ran out, and it is " + stateText(n)
			case n.State == "ready":
				return "ready, set aside for you"
			}
			return stateText(n)
		})
	}
	if len(ready) > 0 {
		// In the order claim takes them.
		slices.SortStableFunc(ready, func(x, y Note) int { return x.age().Compare(y.age()) })
		fmt.Fprintf(w, "\nReady to take: %d of %s\n", len(ready), plural(open, "open task", "open tasks"))
		briefList(w, ready, "fusen tasks --state ready", func(n Note) string {
			// An id made from the title already says it.
			if strings.HasPrefix(n.ID, slug(n.Title)) {
				return ""
			}
			return briefCut(n.Title, 70)
		})
	} else if open > 0 {
		fmt.Fprintf(w, "\nNothing is ready to take (%s: fusen tasks).\n", plural(open, "open task", "open tasks"))
	}

	folders := folderIDs(notes)
	loose := 0
	var cards []Note
	for _, n := range notes {
		switch {
		case n.isFolder():
			cards = append(cards, n)
		case home(n, folders) == "" && !n.finished():
			loose++
		}
	}
	if len(cards) > 0 {
		fmt.Fprintln(w, "\nFolders:")
		briefList(w, cards, "fusen ls", func(n Note) string { return n.Holds.String() })
	}
	if loose > 0 {
		fmt.Fprintf(w, "\n%s in no folder: fusen ls\n", plural(loose, "open note", "open notes"))
	}
	return nil
}

// briefList prints one line per note, the first few, and says where the rest are.
func briefList(w io.Writer, notes []Note, rest string, text func(Note) string) {
	for i, n := range notes {
		if i == briefRows {
			fmt.Fprintf(w, "  and %d more: %s\n", len(notes)-i, rest)
			return
		}
		fmt.Fprintln(w, strings.TrimRight("  "+n.ID+"  "+text(n), " "))
	}
}

// newsByNote sums the events up as one line per note, the note changed last first.
func newsByNote(events []Event) []string {
	type news struct {
		id, title string
		what, who []string
		last      int
	}
	byID := map[string]*news{}
	for _, e := range events {
		n := byID[e.ID]
		if n == nil {
			n = &news{id: e.ID}
			byID[e.ID] = n
		}
		n.title, n.last = cmp.Or(e.Title, n.title), e.N
		n.what = append(n.what, strings.TrimPrefix(e.Type, "task."))
		if who := cmp.Or(e.Holder, e.By); who != "" && !slices.Contains(n.who, who) {
			n.who = append(n.who, who)
		}
	}
	all := make([]*news, 0, len(byID))
	for _, n := range byID {
		all = append(all, n)
	}
	slices.SortFunc(all, func(a, b *news) int { return cmp.Compare(b.last, a.last) })
	var lines []string
	for _, n := range all {
		// Each kind of change once, with how often, in the order it first happened.
		var what []string
		for i, t := range n.what {
			if slices.Index(n.what, t) != i {
				continue
			}
			if k := len(slices.DeleteFunc(slices.Clone(n.what), func(o string) bool { return o != t })); k > 1 {
				t = fmt.Sprintf("%s ×%d", t, k)
			}
			what = append(what, t)
		}
		line := n.id + "  " + strings.Join(what, ", ")
		if len(n.who) > 0 {
			line += " by " + strings.Join(n.who, ", ")
		}
		lines = append(lines, line)
	}
	return lines
}

// briefCut shortens text to fit a line.
func briefCut(text string, width int) string {
	short, more := cut(text, width)
	if more != "" {
		short += "…"
	}
	return short
}

func plural(k int, one, many string) string {
	if k == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", k, many)
}
