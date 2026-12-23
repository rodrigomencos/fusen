package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// shape is a thread in reading order: each reply's number, indented by how deep it sits.
func shape(body string) string {
	_, replies := splitReplies(body)
	var out []string
	for _, r := range threaded(replies) {
		out = append(out, strings.Repeat(">", r.Depth)+fmt.Sprint(r.N))
	}
	return strings.Join(out, " ")
}

func TestThread(t *testing.T) {
	// The first two replies are from before replies had numbers.
	n := Note{ID: "cache", Body: "Pick one.\n\n**claude** · 2026-11-20 14:20\nRedis?\n\n**codex** · 2026-11-20 14:21\nWhy?"}
	for _, r := range []struct {
		who, text string
		to        int
	}{{"claude", "It is shared.", 2}, {"alex", "Fine.", 0}, {"codex", "Two servers.", 1}, {"claude", "Right.", 3}} {
		if _, err := replyTo(&n, r.who, r.text, r.to); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := shape(n.Body), "1 >5 2 >3 >>6 4"; got != want {
		t.Errorf("the thread reads %q, want %q", got, want)
	}
	text, replies := splitReplies(n.Body)
	if r := replies[2]; text != "Pick one." || r.N != 3 || r.To != 2 || r.By != "claude" || r.Text != "It is shared." {
		t.Errorf("under %q, the third reply reads %+v", text, r)
	}
	was := n.Body
	_, err := replyTo(&n, "alex", "Which?", 9)
	if wantErr(t, err, "no_reply"); n.Body != was {
		t.Error("a reply to nothing was written anyway")
	}

	// Merged or edited by hand: every number still names one reply, and none is lost or loops.
	for body, want := range map[string]string{
		"**a** · 2026-11-20 14:20 · #4\nx\n\n**b** · 2026-11-20 14:20 · #4\ny":             "4 5",
		"**a** · 2026-11-20 14:20 · #7 to #3\nx":                                           "7",
		"**a** · 2026-11-20 14:20 · #1 to #2\nx\n\n**b** · 2026-11-20 14:20 · #2 to #1\ny": "1 >2",
	} {
		if got := shape(body); got != want {
			t.Errorf("%q reads %q, want %q", body, got, want)
		}
	}
}

// Anyone may comment on a question, and only the one it asks can answer it.
func TestOnlyTheAskedAnswer(t *testing.T) {
	t.Setenv("USER", "alex")
	s := testBoard(t)
	save(t, s, Note{ID: "cache", Title: "Pick a cache", Task: "claimed", Holder: "claude", Until: time.Now().Add(time.Minute)})
	say := func(who, text string, to int) Note {
		t.Helper()
		return change(t, s, "cache", func(n *Note, _ []Note) error { return answer(n, who, text, to) })
	}
	change(t, s, "cache", func(n *Note, _ []Note) error {
		addReply(n, "claude", "@alex Redis or in-memory?")
		block(n, "claude", "needs_input", "alex")
		return nil
	})
	for _, c := range []struct {
		who, text string
		to        int
	}{
		{"codex", "We run two servers.", 1},    // #2, somebody else
		{"claude", "Good catch.", 2},           // #3, the one who asks
		{"alex", "Two? Since when?", 2},        // #4, the one asked, to somebody else
		{"codex", "@sam knows, since May.", 4}, // #5
	} {
		n := say(c.who, c.text, c.to)
		if n.Task != "blocked" || !waitsOn(n, "alex") || waitsOn(n, "codex") {
			t.Fatalf("after %s said %q it is %s, waiting on alex: %v", c.who, c.text, n.Task, waitsOn(n, "alex"))
		}
		if got := question(n, "alex"); got != "@alex Redis or in-memory?" {
			t.Fatalf("after %s said %q the question reads %q", c.who, c.text, got)
		}
	}
	n, _ := s.Get("cache")
	if got := question(n, "sam"); got != "@sam knows, since May." {
		t.Errorf("sam is asked %q", got)
	}
	if n = say("alex", "Redis then.", 3); n.Task != "claimed" || n.Holder != "claude" || waitsOn(n, "alex") || len(n.Asks) != 0 {
		t.Errorf("after the answer it is %s, held by %q, asking %v", n.Task, n.Holder, n.Asks)
	}

	// A question from before they said whom they ask takes any answer, as it did then.
	save(t, s, Note{ID: "old", Task: "blocked", Holder: "claude", Blocked: "needs_input", Body: "**claude** · 2026-11-20 14:20\n@alex Cap?"})
	if n := change(t, s, "old", func(n *Note, _ []Note) error { return answer(n, "sam", "50.", 0) }); n.Task != "claimed" {
		t.Errorf("an old question stayed %s after an answer", n.Task)
	}
}

func TestWhoToAsk(t *testing.T) {
	t.Setenv("USER", "alex")
	for _, c := range []struct {
		text string
		ask  []string
		want string
	}{
		{"Redis or in-memory?", nil, "alex"},
		{"@codex likes Redis. @alex, which?", nil, "alex"},
		{"@codex @sam which?", nil, "codex sam"},
		{"@codex likes Redis. Which?", []string{"@sam", "codex", "Sam"}, "sam codex"},
		{"Which?", []string{"claude"}, ""},
	} {
		if got := strings.Join(whoToAsk(c.text, c.ask, "claude"), " "); got != c.want {
			t.Errorf("%q with --ask %v asks %q, want %q", c.text, c.ask, got, c.want)
		}
	}
}

// Rewriting a note's text drops nobody's replies, however much of the thread was read.
func TestKeepReplies(t *testing.T) {
	n := Note{Body: "Old text."}
	for _, text := range []string{"one", "two", "three"} {
		addReply(&n, "codex", text)
	}
	_, all := splitReplies(n.Body)
	short, _ := newestReplies(n.Body, 1)
	for name, c := range map[string]struct{ now, want string }{
		"new text alone":           {"New text.", "one two three"},
		"with the newest reply":    {strings.Replace(short, "Old", "New", 1), "one two three"},
		"with the thread as it is": {strings.Replace(n.Body, "Old", "New", 1), "one two three"},
		"with a reply corrected":   {"New text.\n\n" + all[1].head + "\n2", "one 2 three"},
	} {
		text, replies := splitReplies(keepReplies(n.Body, c.now))
		var said []string
		for _, r := range replies {
			said = append(said, r.Text)
		}
		if got := strings.Join(said, " "); text != "New text." || got != c.want {
			t.Errorf("%s: %q over %q, want %q", name, text, got, c.want)
		}
	}
}

// What others say about a task reaches whoever holds it before it is finished.
func TestUnreadRepliesHoldUpDone(t *testing.T) {
	t.Setenv("USER", "alex")
	t.Setenv("FUSEN_AS", "")
	t.Setenv("FUSEN_SESSION", "one")
	s := testBoard(t)
	t.Chdir(s.root())
	save(t, s, Note{ID: "cache", Title: "Pick a cache", Task: "ready"})
	do := func(argv ...string) error { return run(argv) }
	must := func(argv ...string) {
		t.Helper()
		if err := do(argv...); err != nil {
			t.Fatalf("fusen %v: %v", argv, err)
		}
	}
	must("reply", "cache", "Before anyone took it.", "--as", "codex")
	must("claim", "cache", "--as", "claude") // shows the thread
	must("reply", "cache", "This breaks the migration.", "--as", "codex")

	err := do("done", "cache", "Redis it is.", "--as", "claude")
	if wantErr(t, err, "new_replies"); !strings.Contains(err.Error(), "#2 codex: This breaks") || strings.Contains(err.Error(), "Before anyone") {
		t.Fatalf("it says %v", err)
	}
	if n, _ := s.Get("cache"); n.Task != "claimed" || strings.Contains(n.Body, "Redis it is") {
		t.Fatalf("it was settled anyway: %+v", n)
	}
	must("done", "cache", "Redis it is.", "--as", "claude")

	// Talk about a finished task changes neither who finished it nor what came of it.
	must("reply", "cache", "Nice and fast now.", "--as", "codex", "--to", "3")
	n, _ := s.Get("cache")
	if n.Task != "done" || n.By != "claude" || n.Result != 3 {
		t.Errorf("done reads %s by %s with result %d", n.Task, n.By, n.Result)
	}

	// A reply that fusen wait returned was read, and one of your own never holds you up.
	must("reopen", "cache", "--as", "alex")
	must("claim", "cache", "--as", "claude")
	must("reply", "cache", "On it.", "--as", "claude")
	must("reply", "cache", "Mind the TTL.", "--as", "codex")
	must("wait", "cache", "--timeout", "1s", "--as", "claude")
	must("done", "cache", "TTL is 1h.", "--as", "claude")
}

// Two replies written between two looks at the board are two events, each by who wrote it.
func TestEveryReplyIsLogged(t *testing.T) {
	t.Setenv("USER", "alex")
	s := testBoard(t)
	save(t, s, Note{ID: "cache", Title: "Pick a cache", Task: "claimed", Holder: "claude"})
	syncBoard(t, s)
	change(t, s, "cache", func(n *Note, _ []Note) error {
		addReply(n, "claude", "@alex Redis?")
		block(n, "claude", "needs_input", "alex")
		answer(n, "codex", "@sam runs it.", 1)
		n.Body = "Ask @kim too.\n\n" + n.Body
		return nil
	})
	syncBoard(t, s)
	var got []string
	for _, e := range eventsAfter(t, s, 0) {
		got = append(got, fmt.Sprintf("%s %s #%d>%d %v %v", e.Type, e.By, e.Reply, e.To, e.Mentions, e.Waits))
	}
	if want := []string{"replied claude #1>0 [alex kim] []", "replied codex #2>1 [sam] [alex]", "task.blocked codex #0>0 [] []"}; !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// Replies are shown in another order than they are written, and a box still ticks its own line.
func TestBoxesInReplies(t *testing.T) {
	n := Note{Body: "- [ ] text"}
	addReply(&n, "a", "- [ ] one\n```\nleft open")
	addReply(&n, "b", "- [ ] two")
	replyTo(&n, "c", "- [ ] under one", 1)
	for _, l := range noteLines(n.Body, 40, detectTheme()) {
		if !l.box() {
			continue
		}
		var text strings.Builder
		for _, sp := range l.spans[2:] {
			text.WriteString(sp.text)
		}
		if ticked := toggleTask(n.Body, l.task); !strings.Contains(ticked, "- [x] "+text.String()+"\n") && !strings.HasSuffix(ticked, "- [x] "+text.String()) {
			t.Errorf("the box of %q ticks another line:\n%s", text.String(), ticked)
		}
	}
	if items := checklist(n.Body); len(items) != 4 {
		t.Errorf("the checklist has %d items, want 4: %v", len(items), items)
	}
}

func TestLongNamesKeepABookmark(t *testing.T) {
	s := testBoard(t)
	t.Setenv("FUSEN_SESSION", strings.Repeat("s", 40))
	who := "frontend-worker"
	id := strings.Repeat("i", 60)
	if err := s.setBookmark(readMark(who, id), 3); err != nil {
		t.Fatal(err)
	}
	if n, ok := s.bookmark(readMark(who, id)); !ok || n != 3 {
		t.Errorf("got %d, %v", n, ok)
	}
	if n, ok := s.bookmark(readMark(who, id+"2")); ok {
		t.Errorf("another note reads the same bookmark: %d", n)
	}
}
