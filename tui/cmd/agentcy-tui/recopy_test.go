package main

import (
	"slices"
	"testing"
)

// TestRecopyInvite checks that Copy again reuses the prompt after reopening the window.
func TestRecopyInvite(t *testing.T) {
	for _, test := range []struct {
		key, prompt string
	}{
		{"r", "join NEW"},
		{"o", "join OPEN-ROTATED"},
	} {
		t.Run(test.key, func(t *testing.T) {
			fake := &fakeOperator{}
			m := sized(chatModel(t, fake), 52, 18)
			var copies []string
			m.clipboard = func(text string) error {
				copies = append(copies, text)
				return nil
			}
			fake.view.Status.Members["Writer"] = MemberStatus{Role: "worker", State: "invited"}
			m, _ = press(t, m, "ctrl+p")
			if test.key == "o" {
				m, _ = press(t, m, "down")
				fake.view.Status.OpenInvite = true
			}
			m, command := press(t, m, test.key)
			m = drive(t, m, command)
			m, command = press(t, m, "c")
			m = drive(t, m, command)
			m, _ = press(t, m, "esc")
			m, _ = press(t, m, "ctrl+p")
			clickInviteLabel(t, m, "Copy again")
			if !slices.Equal(copies, []string{test.prompt, test.prompt}) {
				t.Fatalf("clipboard writes = %v", copies)
			}
			if len(fake.invites)+len(fake.openInvites) != 1 {
				t.Fatal("copying requested another code")
			}
		})
	}
}
