package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// An agent that asks something is often in a tab nobody is looking at. So a
// task that waits on the person also says so to the terminal its agent runs
// in, which can then mark that tab. It is told with the Program Status
// Protocol (OSC 7501), and nothing else has to be open for it.

// statusWanted reports whether to tell the terminal anything. Terminals ignore
// sequences they do not know, but only Rex is known to show these.
func statusWanted() bool {
	switch os.Getenv("FUSEN_STATUS") {
	case "on":
		return true
	case "off":
		return false
	}
	return os.Getenv("TERM_PROGRAM") == "rex"
}

// report is one program status report. A terminal keeps the newest per id.
type report struct {
	id    string
	state string // working, blocked, done, error, or clear to take it back
	kind  string // for blocked: question or permission
	title string
	msg   string
}

func (r report) String() string {
	out := "\x1b]7501;state=" + r.state + ":id=" + r.id
	if r.state != "clear" {
		out += ":app=fusen"
		if r.kind != "" {
			out += ":kind=" + r.kind
		}
		// The protocol drops a whole report over a control character or a text over its limit.
		if t := oneLine(r.title, 190); t != "" {
			out += ":title=" + base64.StdEncoding.EncodeToString([]byte(t))
		}
		if t := oneLine(r.msg, 500); t != "" {
			out += ":msg=" + base64.StdEncoding.EncodeToString([]byte(t))
		}
	}
	return out + "\x1b\\"
}

// oneLine makes text a single line of at most limit bytes, without control characters.
func oneLine(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
	text = strings.Join(strings.Fields(text), " ")
	for len(text) > limit {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}

// reportID names a note's record. Ids in the protocol are shorter than a note's can be.
func (s Store) reportID(note string) string {
	sum := sha256.Sum256([]byte(s.dir + "\n" + note))
	return fmt.Sprintf("fusen/%x", sum[:8])
}

// tellHere reports to the terminal fusen itself was started in, if there is
// one. An agent's commands usually have none.
func tellHere(r report) {
	if !statusWanted() {
		return
	}
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		tty.WriteString(r.String())
		tty.Close()
	}
}

// pane is the terminal an agent runs in, and the agent's process there.
type pane struct {
	PID int    `json:"pid"`
	TTY string `json:"tty"` // as ps names it, such as ttys004 or pts/3
}

type process struct {
	parent int
	tty    string
}

// agentPane finds the terminal the calling agent runs in. Agents start their
// commands without a terminal, or in one of their own that nobody sees, so it
// is the outermost terminal among the processes that led here.
func agentPane() (pane, bool) {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,tty=").Output()
	if err != nil {
		return pane{}, false
	}
	top := 0
	if block := os.Getenv("REX_BLOCK"); block != "" {
		// Rex itself may have been started from a terminal, which is not the
		// agent's. A guess could mark the wrong tab, so without an answer mark none.
		if top = rexPaneRoot(block); top == 0 {
			return pane{}, false
		}
	}
	return outermost(parsePS(string(out)), os.Getppid(), top)
}

// rexPaneRoot is the process Rex started in a pane, or 0 if Rex does not say.
func rexPaneRoot(block string) int {
	out, err := exec.Command("rex", "--autostart=false", "--timeout=3s", "block", "call", "-b", block, "process").Output()
	if err != nil {
		return 0
	}
	var in struct {
		Child struct {
			PID int `json:"pid"`
		} `json:"child"`
	}
	json.Unmarshal(out, &in)
	return in.Child.PID
}

func parsePS(out string) map[int]process {
	all := map[int]process{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 3 {
			pid, _ := strconv.Atoi(f[0])
			parent, _ := strconv.Atoi(f[1])
			all[pid] = process{parent, f[2]}
		}
	}
	return all
}

// outermost walks up from a process to the last terminal on the way, looking
// no further than the process top. It finds none if top is not on the way.
func outermost(all map[int]process, from, top int) (pane, bool) {
	var p pane
	for pid := from; pid > 1; pid = all[pid].parent {
		if tty := all[pid].tty; tty != "" && !strings.HasPrefix(tty, "?") && tty != "-" && tty != p.TTY {
			p = pane{pid, tty}
		}
		if pid == top {
			return p, p.TTY != ""
		}
	}
	return p, p.TTY != "" && top == 0
}

// tell writes a report to the pane, unless its agent is gone and the
// terminal may be someone else's by now.
func (p pane) tell(r report) {
	out, err := exec.Command("ps", "-o", "tty=", "-p", strconv.Itoa(p.PID)).Output()
	if err != nil || p.TTY == "" || strings.TrimSpace(string(out)) != p.TTY {
		return
	}
	// Never wait on a terminal that is not reading, and never adopt it as our own.
	fd, err := unix.Open("/dev/"+p.TTY, unix.O_WRONLY|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	unix.Write(fd, []byte(r.String()))
}

// The board remembers which pane was told about which note, so whoever
// answers, from wherever, can take the mark down again.

func (s Store) panes() map[string]pane {
	panes := map[string]pane{}
	if data, err := os.ReadFile(s.local("panes.json")); err == nil {
		json.Unmarshal(data, &panes)
	}
	return panes
}

func (s Store) savePanes(panes map[string]pane) error {
	if len(panes) == 0 {
		return os.Remove(s.local("panes.json"))
	}
	data, _ := json.Marshal(panes)
	return writeAtomic(s.local("panes.json"), data)
}

// raise marks the calling agent's tab: its task n waits on the person.
func (s Store) raise(n Note) error {
	if !statusWanted() {
		return nil
	}
	p, ok := agentPane()
	if !ok {
		return nil
	}
	return s.locked(func() error {
		panes := s.panes()
		if old, ok := panes[n.ID]; ok && old != p {
			old.tell(report{id: s.reportID(n.ID), state: "clear"})
		}
		panes[n.ID] = p
		p.tell(s.asking(n))
		return s.savePanes(panes)
	})
}

// lower takes the mark down for every task that no longer waits on an answer.
// It runs with the board locked.
func (s Store) lower(notes []Note) error {
	panes := s.panes()
	before := len(panes)
	for id, p := range panes {
		if !slices.ContainsFunc(notes, func(n Note) bool { return n.ID == id && n.Task == "blocked" }) {
			p.tell(report{id: s.reportID(id), state: "clear"})
			delete(panes, id)
		}
	}
	if len(panes) == before {
		return nil
	}
	return s.savePanes(panes)
}

// asking is the report for a task that waits on the person.
func (s Store) asking(n Note) report {
	r := report{id: s.reportID(n.ID), state: "blocked", kind: "question", title: cmp.Or(n.Title, n.ID), msg: question(n, os.Getenv("USER"))}
	if n.Blocked == confirmDone || n.Blocked == "awaiting_approval" {
		r.kind = "permission"
	}
	return r
}
