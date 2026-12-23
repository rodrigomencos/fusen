package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

// Commands for tasks, replies, and following what changes.

func leaseOf(a args) (time.Duration, error) {
	if !a.has("lease") {
		return defaultLease, nil
	}
	d, err := time.ParseDuration(a.get("lease"))
	if err != nil || d < time.Minute {
		return 0, fmt.Errorf("--lease wants a duration of a minute or more, such as 15m")
	}
	return d, nil
}

func duration(a args, flag string, fallback time.Duration) (time.Duration, error) {
	if !a.has(flag) {
		return fallback, nil
	}
	d, err := time.ParseDuration(a.get(flag))
	if err != nil {
		return 0, fmt.Errorf("--%s wants a duration such as 9m", flag)
	}
	return d, nil
}

func cmdTasks(a args) error {
	if err := a.allow("all", "done", "state", "for", "label", "folder", "json"); err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	notes, _, err := s.Board(author(""))
	if err != nil {
		return err
	}
	tasks, err := pickTasks(notes, a)
	if err != nil {
		return err
	}
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(tasks)
	}
	folders := folderIDs(notes)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tSTATE\tWHO\tFOLDER\tTITLE")
	for _, n := range tasks {
		who := n.For
		switch {
		case n.State == "claimed" || n.State == "blocked":
			who = n.Holder
		case n.finished():
			who = n.By // whoever settled it
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", n.ID, stateText(n), who, home(n, folders), n.Title)
	}
	return w.Flush()
}

var taskStates = []string{"ready", "claimed", "blocked", "waiting", "done", "failed", "canceled"}

// pickTasks keeps the tasks a listing asks for: open ones unless --all or
// --done says otherwise, narrowed by --state, --for, --label and --folder.
// Open tasks come in the order claim takes them, finished ones latest first.
func pickTasks(notes []Note, a args) ([]Note, error) {
	for _, st := range a.flags["state"] {
		if !slices.Contains(taskStates, st) {
			return nil, fmt.Errorf("--state wants one of %s", strings.Join(taskStates, ", "))
		}
	}
	folder := ""
	if a.get("folder") != "" {
		f, err := findFolder(a.get("folder"), notes)
		if err != nil {
			return nil, err
		}
		folder = f.ID
	}
	tasks := slices.DeleteFunc(slices.Clone(notes), func(n Note) bool {
		switch {
		case n.State == "":
			return true
		case a.has("state"):
			if !slices.Contains(a.flags["state"], n.State) {
				return true
			}
		case a.has("done"):
			if !n.finished() {
				return true
			}
		case !a.has("all") && n.finished():
			return true
		}
		if a.has("for") && !strings.EqualFold(n.For, a.get("for")) {
			return true
		}
		if folder != "" && n.Folder != folder {
			return true
		}
		return slices.ContainsFunc(a.flags["label"], func(l string) bool { return !slices.Contains(n.Labels, l) })
	})
	slices.SortStableFunc(tasks, func(x, y Note) int {
		if x.finished() != y.finished() {
			if x.finished() {
				return 1
			}
			return -1
		}
		if x.finished() {
			return y.finishedAt().Compare(x.finishedAt())
		}
		return x.age().Compare(y.age())
	})
	return tasks, nil
}

// stateText says what a task is waiting on, where the state alone does not.
func stateText(n Note) string {
	if n.isFolder() {
		return "folder: " + n.Holds.String()
	}
	switch n.State {
	case "claimed":
		return "claimed until " + n.Until.Local().Format("15:04")
	case "blocked":
		if n.confirming() {
			return "asks if it is completed"
		}
		text := "blocked: " + cmp.Or(n.Blocked, "needs_input")
		if len(n.Asks) > 0 {
			text += ", asks " + strings.Join(n.Asks, ", ")
		}
		return text
	case "waiting":
		return "waiting on " + strings.Join(n.Needs, ", ")
	case "done", "failed", "canceled":
		return n.State + " " + ago(n.finishedAt())
	}
	return n.State
}

// sortNotes orders a listing: newest or oldest by when notes were made,
// changed by when they were last written, or title.
func sortNotes(notes []Note, by string) error {
	var order func(a, b Note) int
	switch by {
	case "newest":
		order = func(a, b Note) int { return b.age().Compare(a.age()) }
	case "oldest":
		order = func(a, b Note) int { return a.age().Compare(b.age()) }
	case "changed":
		order = func(a, b Note) int { return b.Updated.Compare(a.Updated) }
	case "title":
		order = func(a, b Note) int {
			return cmp.Compare(strings.ToLower(cmp.Or(a.Title, a.ID)), strings.ToLower(cmp.Or(b.Title, b.ID)))
		}
	default:
		return fmt.Errorf("--sort wants newest, oldest, changed or title")
	}
	slices.SortStableFunc(notes, order)
	return nil
}

func cmdClaim(a args) error {
	if err := a.allow("as", "lease", "label", "folder", "wait", "json"); err != nil {
		return err
	}
	if len(a.pos) > 1 {
		return errors.New("usage: fusen claim [<id>]")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	lease, err := leaseOf(a)
	if err != nil {
		return err
	}
	wait, err := duration(a, "wait", 0)
	if err != nil {
		return err
	}
	n, err := claimOne(s, a, lease, time.Now().Add(wait))
	if err != nil {
		return err
	}
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(n)
	}
	fmt.Printf("claimed %s until %s (fusen renew %s to keep it)\n\n", n.ID, n.Until.Local().Format("15:04"), n.ID)
	return s.show(n, author(a.get("as")), readReplies)
}

// claimOne claims the named task, or the oldest ready one, trying until the deadline for one to turn up.
func claimOne(s Store, a args, lease time.Duration, deadline time.Time) (Note, error) {
	who := author(a.get("as"))
	if len(a.pos) == 1 {
		return s.change(a.pos[0], func(n *Note, notes []Note) error { return claim(n, notes, who, lease) })
	}
	folder := defaultFolder(a)
	if folder != "" {
		notes, err := s.List()
		if err != nil {
			return Note{}, err
		}
		f, err := findFolder(folder, notes)
		if err != nil {
			return Note{}, err
		}
		folder = f.ID
	}
	for {
		n, err := s.claimNext(who, lease, a.flags["label"], folder)
		if err == nil || !strings.HasPrefix(err.Error(), "nothing_ready") || time.Now().After(deadline) {
			return n, err
		}
		time.Sleep(time.Second)
	}
}

// cmdTask runs the commands that change one task or add to one note.
func cmdTask(verb string, a args) error {
	if err := a.allow("as", "lease", "kind", "ask", "confirm", "to"); err != nil {
		return err
	}
	to := 0
	if a.has("to") {
		var err error
		if to, err = strconv.Atoi(strings.TrimPrefix(a.get("to"), "#")); err != nil || to < 1 || verb != "reply" {
			return errors.New("--to goes with fusen reply, and wants the number of the reply you answer, such as 3")
		}
	}
	if a.has("confirm") && verb != "done" {
		return errors.New("--confirm goes with fusen done")
	}
	needsText := slices.Contains([]string{"fail", "block", "reply", "cancel"}, verb)
	takesText := needsText || verb == "done"
	if len(a.pos) < 1 || (needsText && len(a.pos) < 2) || len(a.pos) > 2 || (!takesText && len(a.pos) > 1) {
		if takesText {
			return fmt.Errorf("usage: fusen %s <id> <text|->", verb)
		}
		return fmt.Errorf("usage: fusen %s <id>", verb)
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	lease, err := leaseOf(a)
	if err != nil {
		return err
	}
	text := ""
	if len(a.pos) == 2 {
		if text, err = readBody(a.pos[1]); err != nil {
			return err
		}
	}
	who := author(a.get("as"))
	var fresh []Reply
	n, err := s.change(a.pos[0], func(n *Note, notes []Note) error {
		if n.isFolder() && verb != "reply" {
			return fmt.Errorf("is_folder: %s is a folder, not a task", n.ID)
		}
		switch verb {
		case "reply":
			if err := answer(n, who, text, to); err != nil {
				return err
			}
			keep(n, who)
			return nil
		case "reopen":
			settle(n, who, "ready")
			return nil
		case "cancel":
			if err := cancel(n, who); err != nil {
				return err
			}
			n.Result = addReply(n, who, text)
			return nil
		case "renew":
			return renew(n, who, lease)
		case "unblock":
			if n.Task != "blocked" {
				return fmt.Errorf("not_blocked: %s is not blocked", n.ID)
			}
			unblock(n)
			return nil
		}
		if err := held(n, notes, who); err != nil {
			return err
		}
		switch verb {
		case "release":
			settle(n, who, "ready")
		case "done", "fail":
			// What someone said about the work may change whether it is finished, so it is read first.
			if fresh = s.unread(who, *n); len(fresh) > 0 {
				return errUnread
			}
			said := 0
			if text != "" {
				said = addReply(n, who, text)
			}
			if a.has("confirm") {
				block(n, who, confirmDone, os.Getenv("USER"))
				return nil
			}
			settle(n, who, map[string]string{"done": "done", "fail": "failed"}[verb])
			n.Result = cmp.Or(said, n.Result)
		case "block":
			asks := whoToAsk(text, a.flags["ask"], who)
			// A question nobody is told about is not asked, so it mentions everyone it is for.
			for _, name := range slices.Backward(asks) {
				if !has(mentions(text), name) {
					text = "@" + name + " " + text
				}
			}
			addReply(n, who, text)
			block(n, who, cmp.Or(a.get("kind"), "needs_input"), asks...)
		}
		return nil
	})
	if errors.Is(err, errUnread) {
		id := a.pos[0]
		// Only these are read: another may have come in since.
		if err := s.setBookmark(readMark(who, id), fresh[len(fresh)-1].N); err != nil {
			return err
		}
		return fmt.Errorf("%w: %s is not settled yet, because it has %s you have not read. If it still holds after these, run the same command again:\n%s",
			errUnread, id, plural(len(fresh), "reply", "replies"), strings.TrimSuffix(unreadText(id, fresh), "\n"))
	}
	if err != nil {
		return err
	}
	if verb == "block" || a.has("confirm") {
		if err := s.raise(n); err != nil {
			return err
		}
	}
	switch {
	case a.has("confirm"):
		where := "on the board"
		if askBeside(s, n.ID) {
			where = "on the board and in a pane beside you"
		}
		fmt.Printf("%s: asked the person %s if it is completed. fusen wait %s returns when they answer\n", n.ID, where, n.ID)
	case verb == "reply" && n.Task == "blocked" && len(n.Asks) > 0 && !strings.EqualFold(n.Holder, who):
		fmt.Printf("replied on %s. Its question still waits on %s\n", n.ID, strings.Join(n.Asks, ", "))
	case verb == "reply":
		fmt.Println("replied on", n.ID)
	case n.Task == "claimed":
		fmt.Printf("%s: claimed by %s until %s\n", n.ID, n.Holder, n.Until.Local().Format("15:04"))
	case verb == "block":
		fmt.Printf("%s: blocked. fusen wait %s returns when someone answers\n", n.ID, n.ID)
	default:
		fmt.Printf("%s: %s\n", n.ID, n.Task)
	}
	if verb == "cancel" {
		// A task that needs a canceled one would wait for ever, so say which ones do.
		notes, err := s.List()
		if err != nil {
			return err
		}
		for _, d := range dependents(n.ID, notes) {
			rest := slices.DeleteFunc(slices.Clone(d.Needs), func(id string) bool { return id == n.ID })
			drop := ` --needs ""`
			if len(rest) > 0 {
				drop = " --needs " + strings.Join(rest, " --needs ")
			}
			fmt.Printf("%s waits on it: cancel that too, or drop the need with fusen edit %s%s\n", d.ID, d.ID, drop)
		}
	}
	return s.showUnread(os.Stdout, who, n)
}

// errUnread keeps a task from being settled over replies its holder has not seen.
var errUnread = errors.New("new_replies")

// cmdRun lets a command be the work: it claims a task, keeps the claim alive
// while the command runs, and settles the task by how the command ends.
func cmdRun(a args) error {
	if err := a.allow("as", "lease", "label", "folder", "result"); err != nil {
		return err
	}
	if len(a.rest) == 0 || len(a.pos) > 1 {
		return errors.New("usage: fusen run [<id>] -- <command>...")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	lease, err := leaseOf(a)
	if err != nil {
		return err
	}
	n, err := claimOne(s, a, lease, time.Now())
	if err != nil {
		return err
	}
	who := author(a.get("as"))
	cmd := exec.Command(a.rest[0], a.rest[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "FUSEN_TASK="+n.ID, "FUSEN_AS="+who)
	// The terminal the command runs in shows how it goes, and that it ended after it has.
	tell := func(state, msg string) {
		tellHere(report{id: s.reportID(n.ID), state: state, title: cmp.Or(n.Title, n.ID), msg: msg})
	}
	finish := func(state, text string) error {
		tell(map[string]string{"done": "done", "failed": "error", "ready": "clear"}[state], text)
		_, err := s.change(n.ID, func(n *Note, notes []Note) error {
			if err := held(n, notes, who); err != nil {
				return err
			}
			// The command has ended either way, so these are shown and hold nothing up.
			if err := s.showUnread(os.Stderr, who, *n); err != nil {
				return err
			}
			if text != "" {
				addReply(n, who, text)
			}
			settle(n, who, state)
			return nil
		})
		s.Sync()
		return err
	}
	if err := cmd.Start(); err != nil {
		finish("ready", "")
		return err
	}
	tell("working", strings.Join(a.rest, " "))
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	beat := time.NewTicker(lease / 3)
	defer beat.Stop()
	for {
		select {
		case err := <-exited:
			if err == nil {
				return finish("done", a.get("result"))
			}
			code := 1
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() > 0 {
				code = exit.ExitCode()
			}
			finish("failed", fmt.Sprintf("`%s` ended with exit code %d", strings.Join(a.rest, " "), code))
			os.Exit(code)
		case sig := <-signals:
			// Stopped from outside: the work is not done and not failed, so the task goes back.
			cmd.Process.Signal(sig)
			<-exited
			finish("ready", "")
			os.Exit(128 + int(sig.(syscall.Signal)))
		case <-beat.C:
			if _, err := s.change(n.ID, func(n *Note, _ []Note) error { return renew(n, who, lease) }); err != nil {
				cmd.Process.Kill()
				<-exited
				return err
			}
		}
	}
}

func cmdInbox(a args) error {
	if err := a.allow("as", "json"); err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	who := author(a.get("as"))
	notes, _, err := s.Board(who)
	if err != nil {
		return err
	}
	notes = slices.DeleteFunc(notes, func(n Note) bool { return !n.NeedsMe })
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(notes)
	}
	if len(notes) == 0 {
		fmt.Println("nothing is waiting on", who)
	}
	for _, n := range notes {
		text, more := cut(question(n, who), 160)
		if more != "" {
			text += "…"
		}
		fmt.Printf("%s  %s\n    %s\n", n.ID, cmp.Or(n.Title, n.ID), text)
	}
	return nil
}

func cmdLog(a args) error {
	if err := a.allow("as", "after", "new", "since", "limit", "all", "json"); err != nil {
		return err
	}
	var since time.Time
	if a.has("since") {
		// A span of time needs no bookmark, so it reads the same for everyone.
		span, days := a.get("since"), 0
		if d, ok := strings.CutSuffix(span, "d"); ok {
			days, _ = strconv.Atoi(d)
			span = "0"
		}
		d, err := time.ParseDuration(span)
		if err != nil || d+time.Duration(days)*24*time.Hour <= 0 {
			return fmt.Errorf("--since wants how far back to look, such as 2h or 3d")
		}
		since = time.Now().Add(-d - time.Duration(days)*24*time.Hour)
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	if err := s.Sync(); err != nil {
		return err
	}
	who := author(a.get("as"))
	limit, after := 20, 0
	if a.has("limit") {
		if limit, err = strconv.Atoi(a.get("limit")); err != nil {
			return fmt.Errorf("--limit: %w", err)
		}
	}
	switch {
	case a.has("after"):
		if after, err = strconv.Atoi(a.get("after")); err != nil {
			return fmt.Errorf("--after: %w", err)
		}
		limit = max(limit, 1<<30)
	case a.has("new"):
		after, _ = s.bookmark(who)
	}
	events, err := s.Events(after, a.has("all"))
	if err != nil {
		return err
	}
	if a.has("since") {
		events = slices.DeleteFunc(events, func(e Event) bool { return e.At.Before(since) })
		if !a.has("limit") {
			limit = len(events)
		}
	}
	if len(events) > limit {
		events = events[len(events)-limit:]
	}
	if a.has("new") {
		if err := s.setBookmark(who, s.Cursor()); err != nil {
			return err
		}
	}
	if a.has("json") {
		return json.NewEncoder(os.Stdout).Encode(events)
	}
	if len(events) == 0 {
		fmt.Println("nothing new")
	}
	for _, e := range events {
		fmt.Println(e)
	}
	return nil
}

// cmdWait blocks until someone else changes the board, and cmdTail prints
// every change as it happens.
func cmdWait(a args) error { return follow(a, true) }
func cmdTail(a args) error { return follow(a, false) }

func follow(a args, once bool) error {
	if err := a.allow("as", "after", "mentions", "timeout", "all", "json"); err != nil {
		return err
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	if err := s.Sync(); err != nil {
		return err
	}
	who := author(a.get("as"))
	timeout, err := duration(a, "timeout", 9*time.Minute)
	if err != nil {
		return err
	}
	after := s.Cursor()
	switch {
	case a.has("after"):
		if after, err = strconv.Atoi(a.get("after")); err != nil {
			return fmt.Errorf("--after: %w", err)
		}
	case !once:
	case len(a.pos) > 0:
		// Waiting on a note starts from the caller's own last word there, so an
		// answer that arrived before the wait began is not missed.
		past, err := s.Events(0, true)
		if err != nil {
			return err
		}
		for _, e := range past {
			if slices.Contains(a.pos, e.ID) && strings.EqualFold(e.By, who) {
				after = e.N
			}
		}
		// And from past what an earlier wait on it already returned.
		for _, id := range a.pos {
			if seen, ok := s.bookmark(who + "@" + id); ok {
				after = max(after, seen)
			}
		}
	default:
		if seen, ok := s.bookmark(who); ok {
			after = seen
		}
		// Whatever already mentions the caller and is unanswered is what it is waiting for.
		if notes, _, err := s.Board(who); err == nil && a.has("mentions") {
			if notes = slices.DeleteFunc(notes, func(n Note) bool { return !n.NeedsMe }); len(notes) > 0 {
				if err := s.setBookmark(who, s.Cursor()); err != nil {
					return err
				}
				return cmdInbox(a.only("as", "json"))
			}
		}
	}
	deadline := time.Now().Add(timeout)
	for {
		events, err := s.Events(after, a.has("all"))
		if err != nil {
			return err
		}
		for _, e := range events {
			after = e.N
			if len(a.pos) > 0 && !slices.Contains(a.pos, e.ID) {
				continue
			}
			if a.has("mentions") && !slices.Contains(e.Mentions, strings.ToLower(who)) {
				continue
			}
			// The caller's own changes are not what it is waiting for, and neither is
			// its task coming back to it, which the answer that caused it already said.
			if once && (strings.EqualFold(e.By, who) || (strings.HasPrefix(e.Type, "task.") && strings.EqualFold(e.Holder, who))) {
				continue
			}
			if a.has("json") {
				json.NewEncoder(os.Stdout).Encode(e)
			} else {
				fmt.Println(e)
			}
			if once {
				// A reply shown whole is read, and does not come up again when the task is finished.
				if _, more := cut(strings.Join(strings.Fields(e.Text), " "), replyCut); e.Reply > 0 && (more == "" || a.has("json")) {
					if n, err := s.Get(e.ID); err == nil {
						if err := s.markReply(who, n, e.Reply); err != nil {
							return err
						}
					}
				}
				if len(a.pos) == 0 {
					return s.setBookmark(who, e.N)
				}
				return s.setBookmark(who+"@"+e.ID, e.N)
			}
		}
		if once && time.Now().After(deadline) {
			return fmt.Errorf("timeout: nothing happened in %s. A timeout is not an answer: wait again, or do other work and check fusen inbox later", timeout)
		}
		time.Sleep(400 * time.Millisecond)
		if err := s.Sync(); err != nil {
			return err
		}
	}
}
