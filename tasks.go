package main

import (
	"cmp"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// A note becomes a task by carrying a task state in its front matter:
//
//	task: claimed
//	claim: claude until 2026-11-20T14:20:00Z
//	needs: write-migration
//	for: codex
//
// An agent claims a task before working on it. The claim is a lease: if the
// agent goes away without settling the task, the lease runs out and the task
// is ready for someone else. Nothing has to run for that to happen, because
// the state is worked out from the clock whenever the task is read.

const defaultLease = 15 * time.Minute

// taskState is what a task is right now: the state in its file, except that a
// lapsed claim makes it ready again and unfinished prerequisites make it wait.
func taskState(n Note, notes []Note) string {
	switch n.Task {
	case "", "blocked", "done", "failed", "canceled":
		return n.Task
	case "claimed":
		if time.Now().Before(n.Until) {
			return "claimed"
		}
	}
	for _, need := range n.Needs {
		if i := slices.IndexFunc(notes, func(o Note) bool { return o.ID == need }); i < 0 || notes[i].Task != "done" {
			return "waiting"
		}
	}
	return "ready"
}

// locked runs fn while holding the board's lock, so two agents changing the
// board at the same moment take turns.
func (s Store) locked(fn func() error) error {
	if err := os.MkdirAll(s.local(""), 0o755); err != nil {
		return err
	}
	// What is under .local describes this machine's view of the board, so it stays out of git.
	if ignore := s.dir + "/.gitignore"; !exists(ignore) {
		os.WriteFile(ignore, []byte(".local/\n"), 0o644)
	}
	f, err := os.OpenFile(s.local("lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// change rewrites one note under the lock. fn also gets every note, for
// rules that depend on other tasks.
func (s Store) change(id string, fn func(n *Note, notes []Note) error) (Note, error) {
	var saved Note
	err := s.locked(func() error {
		notes, err := s.List()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(notes, func(n Note) bool { return n.ID == id })
		if i < 0 {
			return fmt.Errorf("no note %q: %w", id, os.ErrNotExist)
		}
		n := notes[i]
		if err := fn(&n, notes); err != nil {
			return err
		}
		saved, err = s.Save(n)
		return err
	})
	return saved, err
}

// Errors from task commands start with a short reason an agent can match on.

func claim(n *Note, notes []Note, who string, lease time.Duration) error {
	switch state := taskState(*n, notes); {
	case n.isFolder():
		return fmt.Errorf("is_folder: %s is a folder, not a task (fusen claim --folder %s takes a task in it)", n.ID, n.ID)
	case state == "":
		return fmt.Errorf("not_a_task: %s is a plain note (fusen reopen %s makes it a task)", n.ID, n.ID)
	case state == "claimed" && !strings.EqualFold(n.Holder, who):
		return fmt.Errorf("task_claimed: %s holds %s until %s", n.Holder, n.ID, n.Until.Local().Format("15:04"))
	case state == "waiting":
		return fmt.Errorf("task_waiting: %s needs %s finished first", n.ID, strings.Join(n.Needs, ", "))
	case state != "ready" && state != "claimed":
		return fmt.Errorf("task_%s: %s cannot be claimed", state, n.ID)
	case n.For != "" && !strings.EqualFold(n.For, who):
		return fmt.Errorf("task_assigned: %s is for %s", n.ID, n.For)
	}
	n.Task, n.Holder, n.Until, n.By = "claimed", who, time.Now().Add(lease), who
	return nil
}

// claimNext claims the oldest task who may take: those assigned to who
// first, and only those carrying every label and in the folder, if one is given.
func (s Store) claimNext(who string, lease time.Duration, labels []string, folder string) (Note, error) {
	var saved Note
	err := s.locked(func() error {
		notes, err := s.List()
		if err != nil {
			return err
		}
		queue := slices.Clone(notes)
		slices.SortStableFunc(queue, func(a, b Note) int {
			if a.For != b.For {
				return cmp.Compare(b.For, a.For) // assigned before unassigned
			}
			return a.age().Compare(b.age())
		})
		for _, n := range queue {
			if taskState(n, notes) != "ready" || (folder != "" && n.Folder != folder) ||
				slices.ContainsFunc(labels, func(l string) bool { return !slices.Contains(n.Labels, l) }) {
				continue
			}
			if claim(&n, notes, who, lease) == nil {
				saved, err = s.Save(n)
				return err
			}
		}
		if folder != "" {
			return fmt.Errorf("nothing_ready: no task in %s is ready for %s", folder, who)
		}
		return fmt.Errorf("nothing_ready: no task is ready for %s", who)
	})
	return saved, err
}

// age orders tasks in the queue: by when they were made, or last written when that is unknown.
func (n Note) age() time.Time {
	if n.Created.IsZero() {
		return n.Updated
	}
	return n.Created
}

// held checks that who may settle a task: it is a task, nobody called it off,
// and nobody else has a live claim on it.
func held(n *Note, notes []Note, who string) error {
	if n.Task == "" {
		return fmt.Errorf("not_a_task: %s is a plain note", n.ID)
	}
	if err := calledOff(*n); err != nil {
		return err
	}
	if taskState(*n, notes) == "claimed" && !strings.EqualFold(n.Holder, who) {
		return fmt.Errorf("claim_lost: %s holds %s now, stop working on it", n.Holder, n.ID)
	}
	return nil
}

func renew(n *Note, who string, lease time.Duration) error {
	if err := calledOff(*n); err != nil {
		return err
	}
	if n.Task != "claimed" || !strings.EqualFold(n.Holder, who) {
		return fmt.Errorf("claim_lost: %s does not hold %s, stop working on it", who, n.ID)
	}
	n.Until = time.Now().Add(lease)
	return nil
}

// keep gives whoever holds a task a fresh lease when they write to it: a
// reply or an edit shows they are still on it. A longer lease is not cut
// short, and a task someone else has taken since stays theirs.
func keep(n *Note, who string) {
	if n.Task != "claimed" || !strings.EqualFold(n.Holder, who) {
		return
	}
	if until := time.Now().Add(defaultLease); until.After(n.Until) {
		n.Until = until
	}
}

// calledOff is the error for working on a task that was canceled meanwhile.
func calledOff(n Note) error {
	if n.Task == "canceled" {
		return fmt.Errorf("task_canceled: %s canceled %s, stop working on it", cmp.Or(n.By, "someone"), n.ID)
	}
	return nil
}

// settle moves a task to a state nobody holds: ready, done, failed or canceled.
func settle(n *Note, who, state string) {
	n.Task, n.Holder, n.Until, n.Blocked, n.By = state, "", time.Time{}, "", who
	n.Finished = time.Time{}
	if n.finished() {
		n.Finished = time.Now()
	}
}

// finished reports whether a task is settled for good, done, failed or
// canceled, and so sits on the board's Done shelf instead of the canvas.
func (n Note) finished() bool { return n.Task == "done" || n.Task == "failed" || n.Task == "canceled" }

// cancel calls a task off: nobody should do it any more. Whoever holds it
// loses the claim, and hears so the next time they renew or settle it.
func cancel(n *Note, who string) error {
	switch {
	case n.Task == "":
		return fmt.Errorf("not_a_task: %s is a plain note", n.ID)
	case n.finished():
		return fmt.Errorf("task_%s: %s is already %s (fusen reopen %s puts it back)", n.Task, n.ID, n.Task, n.ID)
	}
	settle(n, who, "canceled")
	return nil
}

// dependents lists the unfinished tasks that need id.
func dependents(id string, notes []Note) []Note {
	var out []Note
	for _, n := range notes {
		if n.Task != "" && !n.finished() && slices.Contains(n.Needs, id) {
			out = append(out, n)
		}
	}
	return out
}

// finishedAt is when a task was settled, or when its file was last written if it does not say.
func (n Note) finishedAt() time.Time {
	if n.Finished.IsZero() {
		return n.Updated
	}
	return n.Finished
}

// block parks a task on a question. The holder keeps it, with no deadline,
// until someone answers.
func block(n *Note, who, kind string) {
	n.Task, n.Holder, n.Until, n.Blocked, n.By = "blocked", who, time.Time{}, kind, who
}

// unblock hands a blocked task back to whoever was holding it, with a fresh lease.
func unblock(n *Note) {
	n.Blocked = ""
	if n.Holder == "" {
		n.Task = "ready"
		return
	}
	n.Task, n.Until = "claimed", time.Now().Add(defaultLease)
}

// ---------- Replies and mentions ----------

// A reply is a paragraph at the end of a note that opens with a line naming who wrote it and when.
var reReply = regexp.MustCompile(`(?m)^\*\*([^*\n]+)\*\* · \d{4}-\d{2}-\d{2} \d{2}:\d{2}$`)

func addReply(n *Note, who, text string) {
	n.Body = trimBody(n.Body) + "\n\n**" + who + "** · " + time.Now().Format("2006-01-02 15:04") + "\n" + strings.TrimSpace(text)
	n.By = who
}

// lastReply is the text of a note's newest reply.
func lastReply(body string) string {
	all := reReply.FindAllStringIndex(body, -1)
	if len(all) == 0 {
		return ""
	}
	return strings.TrimSpace(body[all[len(all)-1][1]:])
}

// newestReplies shortens a note's text to what comes before its replies and
// the newest k of them. It also says how many replies it left out.
func newestReplies(body string, k int) (string, int) {
	all := reReply.FindAllStringIndex(body, -1)
	out := len(all) - max(k, 0)
	if out <= 0 {
		return body, 0
	}
	short := trimBody(body[:all[0][0]])
	if out < len(all) {
		short += "\n\n" + body[all[out][0]:]
	}
	return short, out
}

var (
	reMention    = regexp.MustCompile(`(?:^|[^\w@./-])@([A-Za-z0-9][\w.-]*)`)
	reInlineCode = regexp.MustCompile("`[^`\n]*`")
)

// mentions lists the names written as @name in text, in lower case, leaving out code.
func mentions(text string) []string {
	var prose strings.Builder
	fenced := false
	for _, l := range strings.Split(text, "\n") {
		if reFence.MatchString(l) {
			fenced = !fenced
		} else if !fenced {
			prose.WriteString(reInlineCode.ReplaceAllString(l, "") + "\n")
		}
	}
	var names []string
	for _, m := range reMention.FindAllStringSubmatch(prose.String(), -1) {
		names = append(names, strings.ToLower(strings.TrimRight(m[1], ".-")))
	}
	return names
}

// waitsOn reports whether a note is waiting on who: it mentions them and they
// have not replied, or it asks the person at this machine if it is completed.
func waitsOn(n Note, who string) bool {
	return needsReply(n, who) || (n.confirming() && strings.EqualFold(who, os.Getenv("USER")))
}

// question is what a note that waits on someone asks them, on one line.
func question(n Note) string {
	text := strings.Join(strings.Fields(cmp.Or(lastReply(n.Body), n.Body)), " ")
	if n.confirming() {
		return strings.TrimSpace("Is it completed? " + text)
	}
	return text
}

// needsReply reports whether a note has an open mention of who: it mentions them
// somewhere after the last reply they wrote.
func needsReply(n Note, who string) bool {
	from := 0
	for _, m := range reReply.FindAllStringSubmatchIndex(n.Body, -1) {
		if strings.EqualFold(n.Body[m[2]:m[3]], who) {
			from = m[1]
		}
	}
	return slices.Contains(mentions(n.Body[from:]), strings.ToLower(who))
}
