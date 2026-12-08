package main

import (
	"strings"
	"testing"
)

// Items are numbered among all of a note's checklist lines, code left out, so
// a number still means the same line after others are ticked.
func TestChecklist(t *testing.T) {
	body := "- [x] tag\n```\n- [ ] not an item\n```\n- plain\n  * [ ] smoke test\n1. [ ] announce"
	items := checklist(body)
	if len(items) != 3 || !items[0].Done || items[1].Text != "smoke test" || items[2].N != 3 {
		t.Fatalf("got %+v", items)
	}
	body = toggleTask(body, items[1].N-1)
	if !strings.Contains(body, "* [x] smoke test") || !checklist(body)[1].Done || checklist(body)[2].Done {
		t.Fatalf("ticking item 2 gave:\n%s", body)
	}
}
