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
	result := 0
	if _, replies := splitReplies(n.Body); n.confirming() && n.Question > 0 {
		result = n.Question // what was done, whatever was said about it since
	} else if len(replies) > 0 {
		result = replies[len(replies)-1].N
	}
	n.Task, n.Holder, n.Until, n.By = state, "", time.Time{}, who
	n.Blocked, n.Asks, n.Question = "", nil, 0
	n.Finished, n.Result = time.Time{}, 0
	if n.finished() {
		n.Finished, n.Result = time.Now(), result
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

// block parks a task on what who last said: a question for the ones it asks.
// The holder keeps it, with no deadline, until one of them answers.
func block(n *Note, who, kind string, asks ...string) {
	n.Task, n.Holder, n.Until, n.Blocked, n.By = "blocked", who, time.Time{}, kind, who
	n.Asks, n.Question = asks, 0
	_, replies := splitReplies(n.Body)
	for _, r := range replies {
		if strings.EqualFold(r.By, who) {
			n.Question = r.N
		}
	}
}

// whoToAsk is who a question is for, and so who can answer it: the ones --ask
// names, else the person at this machine if the text mentions them or nobody,
// else whoever it mentions.
func whoToAsk(text string, ask []string, who string) []string {
	person, named := os.Getenv("USER"), mentions(text)
	switch {
	case len(ask) > 0:
	case len(named) == 0 || slices.Contains(named, strings.ToLower(person)):
		ask = []string{person}
	default:
		ask = named
	}
	var out []string
	for _, a := range ask {
		if a = strings.TrimPrefix(a, "@"); a != "" && !strings.EqualFold(a, who) && !has(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// has reports whether names holds name, in any case.
func has(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// answers reports whether a reply by who, to reply number to, answers what a
// task is blocked on. Anyone may comment on a question, but only the ones it
// asks can answer it, and not by talking to someone other than who asked.
func answers(n Note, who string, to int) bool {
	if n.Task != "blocked" || strings.EqualFold(n.Holder, who) {
		return false
	}
	// A question that does not say whom it asks takes an answer from anyone.
	if len(n.Asks) > 0 && !has(n.Asks, who) {
		return false
	}
	_, replies := splitReplies(n.Body)
	r, ok := findReply(replies, to)
	return !ok || strings.EqualFold(r.By, n.Holder)
}

// answer adds a reply. One that answers the question a task is blocked on also
// puts the task back in play.
func answer(n *Note, who, text string, to int) error {
	settles := answers(*n, who, to)
	if _, err := replyTo(n, who, text, to); err != nil {
		return err
	}
	if settles {
		unblock(n)
	}
	return nil
}

// unblock hands a blocked task back to whoever was holding it, with a fresh lease.
func unblock(n *Note) {
	n.Blocked, n.Asks, n.Question = "", nil, 0
	if n.Holder == "" {
		n.Task = "ready"
		return
	}
	n.Task, n.Until = "claimed", time.Now().Add(defaultLease)
}

// ---------- Mentions and questions ----------

var (
	reMention    = regexp.MustCompile(`(?:^|[^\w@./-])@([A-Za-z0-9][\w.-]*)`)
	reInlineCode = regexp.MustCompile("`[^`\n]*`")
)

// mentions lists the names written as @name in text, in lower case, leaving out code.
func mentions(text string) []string {
	var prose strings.Builder
	fenced := false
	for _, l := range strings.Split(text, "\n") {
		if reReply.MatchString(l) {
			fenced = false
		}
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

// waitsOn reports whether a note is waiting on who: its question is for them,
// or it mentions them and they have not replied since.
func waitsOn(n Note, who string) bool {
	if n.Task == "blocked" && has(n.Asks, who) {
		return true
	}
	return needsReply(n, who) || (n.confirming() && len(n.Asks) == 0 && strings.EqualFold(who, os.Getenv("USER")))
}

// asking is the number of the reply that waits on who: the question a task is
// blocked on, or the newest reply that mentions them. It is 0 when that is the
// note's own text, or nothing.
func asking(n Note, who string) int {
	if n.Task == "blocked" && (len(n.Asks) == 0 || has(n.Asks, who)) && n.Question > 0 {
		return n.Question
	}
	_, replies := splitReplies(n.Body)
	for _, r := range slices.Backward(replies) {
		if slices.Contains(mentions(r.Text), strings.ToLower(who)) {
			return r.N
		}
	}
	return 0
}

// question is what a note that waits on who asks them, on one line.
func question(n Note, who string) string {
	text, replies := splitReplies(n.Body)
	if r, ok := findReply(replies, asking(n, who)); ok {
		text = r.Text
	} else if len(replies) > 0 && !slices.Contains(mentions(text), strings.ToLower(who)) {
		text = replies[len(replies)-1].Text
	}
	text = strings.Join(strings.Fields(text), " ")
	if n.confirming() {
		return strings.TrimSpace("Is it completed? " + text)
	}
	return text
}

// needsReply reports whether a note has an open mention of who: it mentions them
// somewhere after the last reply they wrote.
func needsReply(n Note, who string) bool {
	from := 0
	_, replies := splitReplies(n.Body)
	for _, r := range replies {
		if strings.EqualFold(r.By, who) {
			from = r.start + len(r.head)
		}
	}
	return slices.Contains(mentions(n.Body[from:]), strings.ToLower(who))
}
