package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"
)

// An agent that finishes a task with --confirm leaves the last word to the
// person: the task is blocked on whether it is completed. Settling it as done
// says yes. A reply says what is missing and hands it back to the agent.
const confirmDone = "confirm_done"

func (n Note) confirming() bool { return n.Task == "blocked" && n.Blocked == confirmDone }

// askBeside opens a small pane next to the agent's that asks the person, when
// the agent runs in Rex. It does not take the focus: a key meant for the agent
// must not answer for the person.
func askBeside(s Store, id string) bool {
	block := os.Getenv("REX_BLOCK")
	self, err := os.Executable()
	if err != nil || block == "" || !statusWanted() {
		return false
	}
	return exec.Command("rex", "split", "-b", block, "--split=below", "--ratio=30", "--focus=false",
		"--label", "Completed?", "--shell=none", "--cwd", s.root(), "--", self, "confirm", id).Run() == nil
}

// cmdConfirm asks the person whether a task is completed, and closes by
// itself when it is answered somewhere else.
func cmdConfirm(a args) error {
	if err := a.allow(); err != nil {
		return err
	}
	if len(a.pos) != 1 {
		return errors.New("usage: fusen confirm <id>")
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	n, err := s.Get(a.pos[0])
	if err != nil {
		return err
	}
	if !n.confirming() {
		return fmt.Errorf("not_confirming: nobody is asking whether %s is completed", n.ID)
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("fusen confirm needs a terminal: it is for the person to answer")
	}
	in := textinput.New()
	in.Prompt, in.Placeholder = "> ", "What is missing?"
	end, err := tea.NewProgram(&confirmation{store: s, note: n, th: detectTheme(), in: in}, tea.WithAltScreen()).Run()
	if err != nil {
		return err
	}
	return end.(*confirmation).err
}

type confirmation struct {
	store  Store
	note   Note
	th     theme
	in     textinput.Model
	notYet bool // the person said no and is typing why
	w, h   int
	err    error
}

func (c *confirmation) Init() tea.Cmd { return tick() }

func (c *confirmation) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.w, c.h = msg.Width, msg.Height
		c.in.Width = max(c.w-6, 10)
	case tickMsg:
		n, err := c.store.Get(c.note.ID)
		if err != nil || !n.confirming() {
			return c, tea.Quit // answered somewhere else, or gone
		}
		c.note = n
		return c, tick()
	case tea.KeyMsg:
		switch k := msg.String(); {
		case k == "ctrl+c":
			return c, tea.Quit
		case c.notYet && k == "esc":
			c.notYet = false
			c.in.Blur()
			return c, nil
		case c.notYet && k == "enter":
			return c, c.answer(false, cmp.Or(strings.TrimSpace(c.in.Value()), "Not completed yet."))
		case c.notYet:
		case k == "y":
			return c, c.answer(true, "")
		case k == "n":
			c.notYet = true
			return c, c.in.Focus()
		case k == "esc" || k == "q":
			return c, tea.Quit
		}
	}
	var cmd tea.Cmd
	c.in, cmd = c.in.Update(msg)
	return c, cmd
}

// answer settles the task, or hands it back with what is missing.
func (c *confirmation) answer(completed bool, missing string) tea.Cmd {
	person := os.Getenv("USER")
	_, c.err = c.store.change(c.note.ID, func(n *Note, _ []Note) error {
		switch {
		case !n.confirming():
			return fmt.Errorf("not_confirming: %s was answered in the meantime", n.ID)
		case completed:
			settle(n, person, "done")
		default:
			addReply(n, person, missing)
			unblock(n)
		}
		return nil
	})
	return tea.Quit
}

func (c *confirmation) View() string {
	if c.w == 0 {
		return ""
	}
	muted := lipgloss.NewStyle().Foreground(lipgloss.Color(c.th.muted))
	accent := lipgloss.NewStyle().Foreground(lipgloss.Color(c.th.accent)).Bold(true)
	head := accent.Render("Is this completed?") + "  " + lipgloss.NewStyle().Bold(true).Render(cmp.Or(c.note.Title, c.note.ID)) +
		muted.Render("  "+c.note.Holder)
	keys := accent.Render("y") + " completed   " + accent.Render("n") + " not yet   " + muted.Render("esc decide later")
	if c.notYet {
		keys = c.in.View() + "\n" + muted.Render("enter sends it back to "+cmp.Or(c.note.Holder, "the queue")+"   esc goes back")
	}
	wrap := lipgloss.NewStyle().Width(max(c.w-2, 1))
	head, keys = wrap.Render(head), wrap.Render(keys)
	// What was done gets the rows that are left, and loses its end before the keys do.
	rows := c.h - lipgloss.Height(head) - lipgloss.Height(keys) - 2
	parts := []string{head}
	_, replies := splitReplies(c.note.Body)
	if said, ok := findReply(replies, c.note.Question); ok && rows > 0 {
		parts = append(parts, "", wrap.MaxHeight(rows).Render(said.Text))
	}
	return lipgloss.NewStyle().PaddingLeft(1).Render(strings.Join(append(parts, "", keys), "\n"))
}
