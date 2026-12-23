package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// A checklist is the "- [ ] item" lines of a note's text. What is left
// unticked is usually what waits on someone, and it stays behind when the
// task is done and leaves the listings. todo gathers those lines from the
// whole board, and check ticks one without rewriting the note.

// Item is one checklist line. N counts every item of the note from 1, ticked
// or not, so a number keeps meaning the same line as others get ticked.
type Item struct {
	N    int    `json:"n"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

// checklist lists a note's items, counting as toggleTask does.
func checklist(body string) []Item {
	var items []Item
	fenced := false
	for _, l := range strings.Split(body, "\n") {
		if reReply.MatchString(l) {
			fenced = false
		}
		if reFence.MatchString(l) {
			fenced = !fenced
			continue
		}
		m := reItem.FindStringSubmatch(l)
		if fenced || m == nil {
			continue
		}
		if t := reTask.FindStringSubmatch(m[3]); t != nil {
			items = append(items, Item{N: len(items) + 1, Text: strings.TrimSpace(t[2]), Done: t[1] != " "})
		}
	}
	return items
}

// todoNote is a note with the checklist items a listing asked for.
type todoNote struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Folder string `json:"folder,omitempty"`
	State  string `json:"state,omitempty"`
	Items  []Item `json:"items"`
}

func cmdTodo(a args) error {
	if err := a.allow("as", "label", "all", "json"); err != nil {
		return err
	}
	if len(a.pos) > 1 {
		return errors.New("usage: fusen todo [<id|folder>]")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	notes, _, err := s.Board(author(a.get("as")))
	if err != nil {
		return err
	}
	folders := folderIDs(notes)
	if len(a.pos) == 1 {
		// A folder means the notes in it, anything else one note.
		in := a.pos[0]
		if f, err := findFolder(in, notes); err == nil {
			notes = slices.DeleteFunc(notes, func(n Note) bool { return home(n, folders) != f.ID })
		} else if notes = slices.DeleteFunc(notes, func(n Note) bool { return n.ID != in }); len(notes) == 0 {
			return fmt.Errorf("no note or folder %q: %w", in, os.ErrNotExist)
		}
	}
	// What was changed last is most likely what someone is waiting for.
	slices.SortStableFunc(notes, func(x, y Note) int { return y.Updated.Compare(x.Updated) })
	var list []todoNote
	open := 0
	for _, n := range notes {
		// Nobody should do what is left of a task that was called off.
		if n.Task == "canceled" || (a.has("label") && !slices.Contains(n.Labels, a.get("label"))) {
			continue
		}
		items := checklist(n.Body)
		if !a.has("all") {
			items = slices.DeleteFunc(items, func(i Item) bool { return i.Done })
		}
		if len(items) == 0 {
			continue
		}
		for _, i := range items {
			if !i.Done {
				open++
			}
		}
		list = append(list, todoNote{ID: n.ID, Title: n.Title, Folder: home(n, folders), State: n.State, Items: items})
	}
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(list)
	}
	if len(list) == 0 {
		fmt.Println("no open checklist items")
		return nil
	}
	for _, n := range list {
		head := n.ID
		if n.Title != "" {
			head += "  " + n.Title
		}
		if n.State != "" {
			head += "  (" + n.State + ")"
		}
		fmt.Println(head)
		for _, i := range n.Items {
			mark := " "
			if i.Done {
				mark = "x"
			}
			text, more := cut(i.Text, 200)
			if more != "" {
				text += "…"
			}
			fmt.Printf("  %2d [%s] %s\n", i.N, mark, text)
		}
	}
	fmt.Printf("\n%d open in %d notes. fusen check <id> <number> ticks one off\n", open, len(list))
	return nil
}

// cmdCheck ticks checklist items by the numbers todo gives them, or unticks them.
func cmdCheck(verb string, a args) error {
	if err := a.allow("as"); err != nil {
		return err
	}
	if len(a.pos) < 2 {
		return fmt.Errorf("usage: fusen %s <id> <number>...", verb)
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	done := verb == "check"
	var changed []Item
	_, err = s.change(a.pos[0], func(n *Note, _ []Note) error {
		items := checklist(n.Body)
		for _, arg := range a.pos[1:] {
			k, err := strconv.Atoi(arg)
			if err != nil || k < 1 || k > len(items) {
				return fmt.Errorf("no_item: %s has no checklist item %s (it has %d: fusen todo %s --all numbers them)", n.ID, arg, len(items), n.ID)
			}
			if items[k-1].Done != done {
				n.Body = toggleTask(n.Body, k-1)
				items[k-1].Done = done
			}
			changed = append(changed, items[k-1])
		}
		n.By = author(a.get("as"))
		return nil
	})
	if err != nil {
		return err
	}
	for _, i := range changed {
		mark := " "
		if i.Done {
			mark = "x"
		}
		fmt.Printf("%2d [%s] %s\n", i.N, mark, i.Text)
	}
	return nil
}
