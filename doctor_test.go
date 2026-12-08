package main

import (
	"slices"
	"testing"
	"time"
)

func TestDoctor(t *testing.T) {
	now := time.Now()
	notes := []Note{
		{ID: "left", Title: "Left behind", Task: "claimed", Holder: "codex", Until: now.Add(-time.Hour), Updated: now},
		{ID: "live", Title: "In hand", Task: "claimed", Holder: "codex", Until: now.Add(time.Hour), Updated: now},
		{ID: "off", Title: "Called off", Task: "canceled", Updated: now},
		{ID: "after", Title: "After it", Task: "ready", Needs: []string{"off", "gone"}, Updated: now},
		{ID: "old", Title: "Next: an old idea", Updated: now.Add(-40 * 24 * time.Hour)},
		{ID: "old-done", Title: "Shipped long ago", Task: "done", Updated: now.Add(-40 * 24 * time.Hour)},
		{ID: "n1", Title: "Notifier 1: recorder", Labels: []string{"go"}, Updated: now},
		{ID: "n2", Title: "Notifier 2: payloads", Labels: []string{"go"}, Updated: now},
		{ID: "n3", Title: "Notifier 3: cutover", Labels: []string{"go"}, Folder: "nowhere", Updated: now},
		{ID: "dated", Title: "Nov 24: fixes", Updated: now},
	}
	var got []string
	for _, f := range examine(notes, now, 30) {
		got = append(got, f.Check+" "+f.IDs[0])
	}
	want := []string{"claim_ran_out left", "label_without_folder n1", "needs_canceled after", "needs_missing after",
		"no_such_folder n3", "numbered_titles n1", "stale old", "status_in_title old"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}
