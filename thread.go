package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Replies sit under a note's text in the order they were written. Each opens
// with a line naming who wrote it and when, its number, and the reply it
// answers if it answers one:
//
//	**codex** · 2026-11-20 14:20 · #4 to #3
//
// Replies written before they had numbers count from the top.
var reReply = regexp.MustCompile(`(?m)^\*\*([^*\n]+)\*\* · (\d{4}-\d{2}-\d{2} \d{2}:\d{2})(?: · #(\d+)(?: to #(\d+))?)?$`)

// Reply is one reply under a note.
type Reply struct {
	N     int    // its number in the thread
	By    string // who wrote it
	At    string // when, as its first line says
	To    int    // the reply it answers, or 0 for the note itself
	Text  string
	Depth int // how deep in the thread it sits, filled in by threaded

	head  string // its first line
	start int    // where it starts in the note's body
}

const (
	maxNest     = 2 // how many levels of nesting a thread is shown with
	readReplies = 5 // how many of the newest replies a note is read with, unless asked for more
)

// splitReplies takes a note's body apart: the text, and the replies under it.
func splitReplies(body string) (string, []Reply) {
	all := reReply.FindAllStringSubmatchIndex(body, -1)
	if len(all) == 0 {
		return body, nil
	}
	group := func(m []int, k int) string {
		if m[2*k] < 0 {
			return ""
		}
		return body[m[2*k]:m[2*k+1]]
	}
	replies := make([]Reply, len(all))
	last := 0
	for i, m := range all {
		end := len(body)
		if i+1 < len(all) {
			end = all[i+1][0]
		}
		r := Reply{By: group(m, 1), At: group(m, 2), Text: strings.TrimSpace(body[m[1]:end]), head: group(m, 0), start: m[0]}
		r.N, _ = strconv.Atoi(group(m, 3))
		r.To, _ = strconv.Atoi(group(m, 4))
		// Numbers only go up, whatever was merged or edited by hand, so each names one reply.
		if r.N <= last {
			r.N = last + 1
		}
		last = r.N
		replies[i] = r
	}
	return trimBody(body[:all[0][0]]), replies
}

func findReply(replies []Reply, n int) (Reply, bool) {
	if i := slices.IndexFunc(replies, func(r Reply) bool { return r.N == n }); i >= 0 {
		return replies[i], true
	}
	return Reply{}, false
}

// threaded puts replies in reading order, each under the one it answers.
func threaded(replies []Reply) []Reply {
	under, known := map[int][]Reply{}, map[int]bool{}
	for _, r := range replies {
		if !known[r.To] {
			r.To = 0 // what it answers is gone
		}
		known[r.N] = true
		under[r.To] = append(under[r.To], r)
	}
	out := make([]Reply, 0, len(replies))
	var add func(to, depth int)
	add = func(to, depth int) {
		for _, r := range under[to] {
			r.Depth = depth
			out = append(out, r)
			add(r.N, depth+1)
		}
	}
	add(0, 0)
	return out
}

// addReply puts a reply to the note itself under it, and gives its number.
func addReply(n *Note, who, text string) int {
	k, _ := replyTo(n, who, text, 0)
	return k
}

// replyTo puts a reply under a note, answering reply number to, or the note itself with 0.
func replyTo(n *Note, who, text string, to int) (int, error) {
	_, replies := splitReplies(n.Body)
	k := 1
	if len(replies) > 0 {
		k = replies[len(replies)-1].N + 1
	}
	head := fmt.Sprintf("**%s** · %s · #%d", who, time.Now().Format("2006-01-02 15:04"), k)
	if to != 0 {
		if _, ok := findReply(replies, to); !ok {
			return 0, fmt.Errorf("no_reply: %s has no reply #%d (fusen read %s --all shows the thread)", n.ID, to, n.ID)
		}
		head += fmt.Sprintf(" to #%d", to)
	}
	n.Body = strings.TrimLeft(trimBody(n.Body)+"\n\n"+head+"\n"+strings.TrimSpace(text), "\n")
	// Who settled a task stays on it, whoever talks about it afterwards.
	if !n.finished() {
		n.By = who
	}
	return k, nil
}

// lastReply is the text of a note's newest reply.
func lastReply(body string) string {
	_, replies := splitReplies(body)
	if len(replies) == 0 {
		return ""
	}
	return replies[len(replies)-1].Text
}

// newestReplies shortens a note's text to what comes before its replies and
// the newest k of them. It also says how many replies it left out.
func newestReplies(body string, k int) (string, int) {
	text, replies := splitReplies(body)
	out := len(replies) - max(k, 0)
	if out <= 0 {
		return body, 0
	}
	if out < len(replies) {
		text = strings.TrimLeft(text+"\n\n"+body[replies[out].start:], "\n")
	}
	return text, out
}

// keepReplies puts the replies a note had back under text written in its
// place. An agent that rewrites a note may have read only the newest of them,
// and what others wrote is not its to drop. Replies the new text brings along
// are taken as they are there.
func keepReplies(was, now string) string {
	_, had := splitReplies(was)
	if len(had) == 0 {
		return now
	}
	text, given := splitReplies(now)
	parts := []string{trimBody(text)}
	for _, r := range had {
		if i := slices.IndexFunc(given, func(g Reply) bool { return g.head == r.head }); i >= 0 {
			r = given[i]
			given = slices.Delete(given, i, i+1)
		}
		parts = append(parts, r.head+"\n"+r.Text)
	}
	for _, r := range given {
		parts = append(parts, r.head+"\n"+r.Text)
	}
	return strings.TrimLeft(strings.Join(parts, "\n\n"), "\n")
}

// ---------- What the one doing a task has not read yet ----------

// Whoever holds a task should hear what others say about it before finishing
// it, not after. So each session keeps the number of the last reply it was
// shown on a task, and the commands it works with show it what came since.

func readMark(who, id string) string {
	return reNotInName.ReplaceAllString(who, "-") + "@" + id + ".replies"
}

// unread is what others replied on a task since who, who holds it, last saw its thread.
func (s Store) unread(who string, n Note) []Reply {
	if n.Holder == "" || !strings.EqualFold(n.Holder, who) {
		return nil
	}
	seen, _ := s.bookmark(readMark(who, n.ID))
	_, replies := splitReplies(n.Body)
	return slices.DeleteFunc(replies, func(r Reply) bool { return r.N <= seen || strings.EqualFold(r.By, who) })
}

// markRead remembers that who was shown the thread from reply number from on.
// If something before that is still unread, it stays so.
func (s Store) markRead(who string, n Note, from int) error {
	fresh := s.unread(who, n)
	if len(fresh) == 0 || fresh[0].N < from {
		return nil
	}
	return s.setBookmark(readMark(who, n.ID), fresh[len(fresh)-1].N)
}

// markReply remembers that who was shown one reply, unless an earlier one is still unread.
func (s Store) markReply(who string, n Note, k int) error {
	if fresh := s.unread(who, n); len(fresh) == 0 || fresh[0].N != k {
		return nil
	}
	return s.setBookmark(readMark(who, n.ID), k)
}

// showUnread prints what others replied on a task since who last saw it, once.
func (s Store) showUnread(w io.Writer, who string, n Note) error {
	fresh := s.unread(who, n)
	if len(fresh) == 0 {
		return nil
	}
	fmt.Fprintf(w, "\n%s on %s:\n%s", plural(len(fresh), "new reply", "new replies"), n.ID, unreadText(n.ID, fresh))
	return s.markRead(who, n, 0)
}

// show prints a note with the newest last of its replies, or all of them when last is below 0.
func (s Store) show(n Note, who string, last int) error {
	from := 0
	if last >= 0 {
		if body, out := newestReplies(n.Body, last); out > 0 {
			_, replies := splitReplies(n.Body)
			from = replies[out-1].N + 1
			short := n
			short.Body = body
			// Said on stderr so the note on stdout stays the note.
			fmt.Fprintf(os.Stderr, "%s: %s left out (fusen read %s --all shows the whole thread)\n", n.ID, plural(out, "earlier reply", "earlier replies"), n.ID)
			if _, err := os.Stdout.Write(short.encode()); err != nil {
				return err
			}
			return s.markRead(who, n, from)
		}
	}
	if _, err := os.Stdout.Write(n.encode()); err != nil {
		return err
	}
	return s.markRead(who, n, from)
}

// unreadText lists replies one to a line: the newest few, and where the rest are.
func unreadText(id string, fresh []Reply) string {
	var b strings.Builder
	if out := len(fresh) - readReplies; out > 0 {
		fmt.Fprintf(&b, "  %d earlier: fusen read %s --all\n", out, id)
		fresh = fresh[out:]
	}
	for _, r := range fresh {
		text, more := cut(strings.Join(strings.Fields(r.Text), " "), 500)
		if more != "" {
			text += "… (fusen read " + id + ")"
		}
		fmt.Fprintf(&b, "  #%d %s%s: %s\n", r.N, r.By, toText(r.To), text)
	}
	return b.String()
}

// toText says which reply another one answers, if it answers one.
func toText(to int) string {
	if to == 0 {
		return ""
	}
	return fmt.Sprintf(" to #%d", to)
}
