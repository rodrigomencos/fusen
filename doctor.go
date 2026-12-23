package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// doctor reads the board for what has drifted out of order: claims nobody
// came back to, tasks waiting on something that will never finish, titles
// doing the work of folders and needs, notes nobody has touched in weeks. It
// changes nothing. Each finding comes with the command that would fix it,
// for whoever reads it to decide.

// Finding is one thing doctor found.
type Finding struct {
	Check string   `json:"check"`
	IDs   []string `json:"ids"`
	Text  string   `json:"text"`
	Fix   string   `json:"fix"`
}

const (
	doctorStale = 30      // days without a write before an open note is asked about
	doctorBig   = 8 << 10 // bytes of text past which a note is hard to read in one go
	doctorGroup = 3       // notes sharing a label or a title prefix that make a folder worth having
)

var (
	// "Notifier 2: ...", "Step 0: ...": a count where needs should say the order.
	reNumbered = regexp.MustCompile(`^(\S.*?)\s+\d+\s*:`)
	// "Next: ...", "Done: ...": a status where the task state should say it.
	reStatus = regexp.MustCompile(`(?i)^(next|later|last|now|todo|wip|done)\s*:`)
	reMonth  = regexp.MustCompile(`(?i)^(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*$`)
)

func cmdDoctor(a args) error {
	if err := a.allow("as", "stale", "json"); err != nil {
		return err
	}
	if len(a.pos) > 0 {
		return errors.New("usage: fusen doctor [--stale DAYS]")
	}
	stale := doctorStale
	if a.has("stale") {
		var err error
		if stale, err = strconv.Atoi(a.get("stale")); err != nil || stale < 1 {
			return errors.New("--stale wants a number of days, such as 30")
		}
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	notes, _, err := s.Board(author(a.get("as")))
	if err != nil {
		return err
	}
	found := examine(notes, time.Now(), stale)
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(found)
	}
	if len(found) == 0 {
		fmt.Println("the board is in order")
		return nil
	}
	for _, f := range found {
		fmt.Printf("%s  %s\n    %s\n", f.Check, f.Text, f.Fix)
	}
	fmt.Printf("\n%d to look at. Nothing was changed.\n", len(found))
	return nil
}

// examine lists what is out of order among notes, as of now.
func examine(notes []Note, now time.Time, staleDays int) []Finding {
	found := []Finding{}
	add := func(check string, ids []string, fix, text string, args ...any) {
		found = append(found, Finding{Check: check, IDs: ids, Text: fmt.Sprintf(text, args...), Fix: fix})
	}
	byID := map[string]Note{}
	for _, n := range notes {
		byID[n.ID] = n
	}
	folders := folderIDs(notes)

	var stale []Note
	for _, n := range notes {
		open := !n.finished() && !n.isFolder()
		if n.Task == "claimed" && now.After(n.Until) {
			add("claim_ran_out", []string{n.ID}, "fusen release "+n.ID+" puts it back in the queue; "+n.Holder+" can claim it again to go on",
				"%s: %s's claim ran out %s", n.ID, n.Holder, ago(n.Until))
		}
		if open && n.Task != "" {
			for _, need := range n.Needs {
				o, ok := byID[need]
				switch {
				case !ok:
					add("needs_missing", []string{n.ID}, "fusen edit "+n.ID+" --needs <id> names the right one, --needs \"\" drops it",
						"%s waits on %s, which is not on the board", n.ID, need)
				case o.Task == "canceled" || o.Task == "failed":
					add("needs_"+o.Task, []string{n.ID}, "fusen reopen "+need+", or fusen edit "+n.ID+" --needs \"\", or fusen cancel "+n.ID+" \"why\"",
						"%s waits on %s, which is %s and will not finish", n.ID, need, o.Task)
				}
			}
		}
		if n.Folder != "" && !n.isFolder() && !folders[n.Folder] {
			add("no_such_folder", []string{n.ID}, "fusen mv "+n.ID+" <folder> puts it in one, / at the top",
				"%s names the folder %s, which does not exist, so it shows at the top", n.ID, n.Folder)
		}
		if open && reStatus.MatchString(n.Title) {
			add("status_in_title", []string{n.ID}, "fusen edit "+n.ID+" --title \"…\" without it; the task state and --needs say what comes when",
				"%s is titled %q", n.ID, n.Title)
		}
		if open && now.Sub(n.Updated) > time.Duration(staleDays)*24*time.Hour {
			stale = append(stale, n)
		}
		// What fusen read gives of it: older replies are left out of that.
		if body, _ := newestReplies(n.Body, readReplies); open && len(body) > doctorBig {
			add("big", []string{n.ID}, "move what is settled into its own note or delete it, so the next reader gets what matters",
				"%s holds %d KB of text", n.ID, len(body)>>10)
		}
	}

	if len(stale) > 0 {
		// One line for all of them, the longest untouched first: an old board has many.
		slices.SortStableFunc(stale, func(a, b Note) int { return a.Updated.Compare(b.Updated) })
		var ids []string
		for _, n := range stale {
			ids = append(ids, n.ID)
		}
		add("stale", ids, "fusen read each, then update it, or fusen rm it if it is no longer true",
			"%d open notes were not written to in %d days, the oldest in %d: %s", len(ids), staleDays, int(now.Sub(stale[0].Updated).Hours()/24), some(ids))
	}

	// Titles that count ("Notifier 1:", "Notifier 2:") are a folder and an order in disguise.
	group := func(key func(Note) []string) (keys []string, by map[string][]string) {
		by = map[string][]string{}
		for _, n := range notes {
			if n.finished() || n.isFolder() {
				continue
			}
			for _, k := range key(n) {
				by[k] = append(by[k], n.ID)
			}
		}
		for k, ids := range by {
			if len(ids) >= doctorGroup {
				keys = append(keys, k)
			}
		}
		slices.SortFunc(keys, func(a, b string) int { return cmp.Or(cmp.Compare(len(by[b]), len(by[a])), cmp.Compare(a, b)) })
		return keys, by
	}
	keys, by := group(func(n Note) []string {
		if m := reNumbered.FindStringSubmatch(n.Title); m != nil && !reMonth.MatchString(m[1]) {
			return []string{m[1]}
		}
		return nil
	})
	for _, k := range keys {
		add("numbered_titles", by[k], "fusen edit <id> --title \"…\" without the number, and --needs <id> where one has to come first",
			"%d notes are titled \"%s N: …\": %s", len(by[k]), k, some(by[k]))
	}
	// Many loose notes under one label are probably one piece of work.
	keys, by = group(func(n Note) []string {
		if home(n, folders) != "" {
			return nil
		}
		return n.Labels
	})
	for _, k := range keys {
		fix := fmt.Sprintf("if they are one piece of work: fusen mkdir %q \"what it is for\", then fusen mv --label %s %s", k, k, slug(k))
		if folders[slug(k)] {
			fix = fmt.Sprintf("fusen mv --label %s %s puts them in the folder of that name", k, slug(k))
		}
		add("label_without_folder", by[k], fix, "%d open notes at the top of the board carry the label %s: %s", len(by[k]), k, some(by[k]))
	}
	slices.SortStableFunc(found, func(a, b Finding) int { return cmp.Compare(a.Check, b.Check) })
	return found
}

// some names the first few ids of a group.
func some(ids []string) string {
	if len(ids) > 4 {
		return strings.Join(ids[:4], ", ") + fmt.Sprintf(" and %d more", len(ids)-4)
	}
	return strings.Join(ids, ", ")
}
