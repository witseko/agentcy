package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestClickCopyNextAfterCopyingACard checks the visible invite controls after a new chat.
func TestClickCopyNextAfterCopyingACard(t *testing.T) {
	for _, height := range []int{14, 30} {
		var copied []string
		m := inviteAfterNewChat(t, height, func(text string) error {
			copied = append(copied, text)
			return nil
		})
		m = clickInviteLabel(t, m, "Copy")
		m = clickInviteLabel(t, m, "Copy next")
		if !slices.Equal(copied, []string{"join LEAD-CODE", "join W"}) {
			t.Fatalf("height %d: clipboard writes = %v, want the lead and first worker prompts", height, copied)
		}
		m = clickInviteLabel(t, m, "Done")
		if m.inviteWindow.open {
			t.Fatalf("height %d: Done left the invite window open", height)
		}
	}
}

// TestCopyNextRetriesAFailedCopy checks that a failed copy keeps its card next in line.
func TestCopyNextRetriesAFailedCopy(t *testing.T) {
	var copied []string
	fail := true
	m := inviteAfterNewChat(t, 30, func(text string) error {
		copied = append(copied, text)
		if fail {
			fail = false
			return errors.New("no clipboard")
		}
		return nil
	})
	m = clickZoneAndDrive(t, m, "copy-next")
	m = clickZoneAndDrive(t, m, "copy-next")
	if !slices.Equal(copied, []string{"join LEAD-CODE", "join LEAD-CODE"}) {
		t.Fatalf("clipboard writes = %v, want the lead prompt again after the failed copy", copied)
	}
}

// TestCopyNextStopsWhenEveryPromptIsCopied checks that Copy next never copies a prompt twice.
func TestCopyNextStopsWhenEveryPromptIsCopied(t *testing.T) {
	var copied []string
	m := inviteAfterNewChat(t, 30, func(text string) error {
		copied = append(copied, text)
		return nil
	})
	cards := len(m.promptSlots())
	for range cards + 1 {
		m = clickZoneAndDrive(t, m, "copy-next")
	}
	if len(copied) != cards || m.nextUncopiedSlot(0) >= 0 {
		t.Fatalf("clipboard writes = %v, copied cards = %v, want each of the %d cards copied once",
			copied, m.inviteWindow.copied, cards)
	}
	if label, _ := m.inviteButtons(); strings.Contains(ansi.Strip(label), "Copy next") {
		t.Fatalf("invite buttons = %q, want no Copy next once every prompt is copied", ansi.Strip(label))
	}
}

// TestCopyNextGetsMissingPrompts checks a chat created outside this UI, such as by an agent
// over MCP: Copy and Copy next ask for each missing prompt and copy it.
func TestCopyNextGetsMissingPrompts(t *testing.T) {
	fake := &fakeOperator{}
	var copied []string
	m := inviteForForeignChat(t, fake, func(text string) error {
		copied = append(copied, text)
		return nil
	})
	m = clickInviteLabel(t, m, "Copy")
	m = clickInviteLabel(t, m, "Copy next")
	m = clickInviteLabel(t, m, "Copy next")

	var names []string
	for _, request := range fake.invites {
		names = append(names, request.Name)
	}
	if want := []string{"Lead", "Worker", "Worker 2"}; !slices.Equal(names, want) {
		t.Fatalf("requested codes for %v, want %v", names, want)
	}
	if len(copied) != 3 || !m.inviteWindow.open {
		t.Fatalf("clipboard writes = %v, window open = %v, want 3 writes in an open window", copied, m.inviteWindow.open)
	}
}

// TestCopyAsksForOneCodeAtATime checks that a second press while a code is on its way does not
// request another code, which would make the first one useless.
func TestCopyAsksForOneCodeAtATime(t *testing.T) {
	fake := &fakeOperator{}
	m := inviteForForeignChat(t, fake, func(string) error { return nil })
	next, first := m.copyInviteSlot(0)
	next, second := next.(model).copyInviteSlot(0)
	if second != nil {
		t.Fatal("the second press sent another request")
	}
	drive(t, next.(model), first)
	if len(fake.invites) != 1 {
		t.Fatalf("invites = %+v, want one", fake.invites)
	}
}

// TestCopyNextRetriesAFailedCode checks that a card stays next in line when its code request fails.
func TestCopyNextRetriesAFailedCode(t *testing.T) {
	fake := &fakeOperator{inviteErr: errors.New("bridge is down")}
	var copied []string
	m := inviteForForeignChat(t, fake, func(text string) error {
		copied = append(copied, text)
		return nil
	})
	m = clickZoneAndDrive(t, m, "copy-next")
	if len(copied) != 0 || m.nextUncopiedSlot(0) != 0 {
		t.Fatalf("clipboard writes = %v, next card = %d, want none and the first card", copied, m.nextUncopiedSlot(0))
	}
	fake.inviteErr = nil
	clickZoneAndDrive(t, m, "copy-next")
	if len(copied) != 1 || fake.invites[1].Name != "Lead" {
		t.Fatalf("clipboard writes = %v, invites = %+v, want the lead again", copied, fake.invites)
	}
}

// TestCopyNextSkipsAForeignOpenInvite checks that Copy next does not stop at, or rotate, a
// shared code from another session.
func TestCopyNextSkipsAForeignOpenInvite(t *testing.T) {
	fake := &fakeOperator{}
	m := inviteForForeignChat(t, fake, func(string) error { return nil })
	m.chat.view.Status.OpenInvite = true
	clickZoneAndDrive(t, m, "copy-next")
	if len(fake.openInvites) != 0 || len(fake.invites) != 1 || fake.invites[0].Name != "Lead" {
		t.Fatalf("open invites = %+v, invites = %+v, want only the lead", fake.openInvites, fake.invites)
	}
}

// inviteForForeignChat opens the invite window of a chat whose prompts this UI never received.
func inviteForForeignChat(t *testing.T, fake *fakeOperator, clipboard func(string) error) model {
	t.Helper()
	m := chatModel(t, fake)
	fake.view.Status.Members = map[string]MemberStatus{
		"Lead":     {Role: "lead", State: "invited"},
		"Worker":   {Role: "worker", State: "invited"},
		"Worker 2": {Role: "worker", State: "invited"},
	}
	m.chat.view.Status.Members = fake.view.Status.Members
	m = sized(m, 100, 30)
	m.clipboard = clipboard
	return m.openInvite("")
}

// inviteAfterNewChat starts a chat with a lead and three workers through the form and returns
// the invite window it opens.
func inviteAfterNewChat(t *testing.T, height int, clipboard func(string) error) model {
	t.Helper()
	fake := &fakeOperator{view: ConversationView{
		Conversation: testConversation,
		Status: ConversationStatus{Open: true, Members: map[string]MemberStatus{
			"Lead":     {Role: "lead", State: "invited"},
			"Worker":   {Role: "worker", State: "invited"},
			"Worker 2": {Role: "worker", State: "invited"},
			"Worker 3": {Role: "worker", State: "invited"},
		}},
	}}
	m := sized(newModel(fake, "/work"), 52, height)
	m.clipboard = clipboard
	next, command := m.openForm()
	m = drive(t, next.(model), command)
	m = typeText(t, m, "Review retries")
	// Add two worker rows to the form before starting the chat.
	m, _ = press(t, m, "ctrl+n")
	m, _ = press(t, m, "ctrl+n")
	m, command = press(t, m, "ctrl+s")
	return drive(t, m, command)
}

// clickZoneAndDrive runs a clickable control by its zone id and applies the messages it sends.
func clickZoneAndDrive(t *testing.T, m model, id string) model {
	t.Helper()
	next, command := m.clickZone(id)
	return drive(t, next.(model), command)
}

// clickInviteLabel clicks a control at the position of its rendered label.
func clickInviteLabel(t *testing.T, m model, label string) model {
	t.Helper()
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	for y, line := range lines[1 : len(lines)-1] {
		if before, _, found := strings.Cut(strings.ToLower(line), strings.ToLower(label)); found {
			m, command := click(t, m, ansi.StringWidth(before), y+1)
			return drive(t, m, command)
		}
	}
	t.Fatalf("height %d: could not find %q in the rendered invite window", m.height, label)
	return m
}

// TestLongSingleLineFieldsStayVisible checks cursor navigation and resize in each input.
func TestLongSingleLineFieldsStayVisible(t *testing.T) {
	newFormModel := func() model {
		m, _ := sized(newModel(&fakeOperator{}, "/work"), 120, 35).openForm()
		return m.(model)
	}
	for _, field := range []struct {
		name  string
		open  func() model
		input func(*model) *textinput.Model
	}{
		{"budget command", func() model {
			m := sized(chatModel(t, &fakeOperator{}), 120, 35)
			next, _ := m.prefillComposer("/budget ", "")
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.chat.input }},
		{"team goal", func() model {
			next, _ := sized(chatModel(t, &fakeOperator{}), 120, 35).startGoal("")
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.goal.input }},
		{"close summary", func() model {
			next, _ := sized(chatModel(t, &fakeOperator{}), 120, 35).askCloseSummary()
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.chat.summary }},
		{"search query", func() model {
			next, _ := sized(newModel(&fakeOperator{}, "/work"), 120, 35).openSearch()
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.search.input }},
		{"chat title", func() model {
			next, _ := sized(chatModel(t, &fakeOperator{}), 120, 35).startRename(testConversation, "")
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.rename.input }},
		{"member rename", func() model {
			next, _ := sized(chatModel(t, &fakeOperator{}), 120, 35).startRenameMember("Reviewer")
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.rename.input }},
		{"saved team name", func() model {
			m := newFormModel()
			m.teamsWindow.open = true
			next, _ := m.startTeamName()
			return next.(model)
		}, func(m *model) *textinput.Model { return &m.teamsWindow.name }},
		{"lead name", func() model {
			m := newFormModel()
			m.form.setFocus(int(fieldLeadName))
			return m
		}, func(m *model) *textinput.Model { return &m.form.leadName }},
		{"worker name", func() model {
			m := newFormModel()
			m.form.setFocus(leadFields)
			return m
		}, func(m *model) *textinput.Model { return &m.form.workers[0].name }},
	} {
		t.Run(field.name, func(t *testing.T) {
			m := field.open()
			value := field.input(&m).Value() + "START" + strings.Repeat("界", 24) + "250k"
			field.input(&m).SetValue(value)
			field.input(&m).CursorEnd()

			m = sized(m, 44, 35)
			assertVisibleText(t, m, "250k")
			next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
			m = next.(model)
			assertVisibleText(t, m, "START")
			if position := field.input(&m).Position(); position != 0 {
				t.Fatalf("Home moved the cursor to %d, want 0", position)
			}
			m = sized(m, 80, 35)
			assertVisibleText(t, m, "START")
			if position := field.input(&m).Position(); position != 0 {
				t.Fatalf("resize moved the cursor to %d, want 0", position)
			}
			next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
			m = next.(model)
			assertVisibleText(t, m, "250k")
			if position := field.input(&m).Position(); position != len([]rune(value)) {
				t.Fatalf("End moved the cursor to %d, want %d", position, len([]rune(value)))
			}
			if got := field.input(&m).Value(); got != value {
				t.Fatalf("input changed from %q to %q", value, got)
			}
		})
	}
}

// TestLongBriefWrapsAndScrolls checks navigation in the multiline field.
func TestLongBriefWrapsAndScrolls(t *testing.T) {
	next, _ := sized(newModel(&fakeOperator{}, "/work"), 100, 25).openForm()
	m := next.(model)
	value := "START\n" + strings.Repeat("界", 85) + "\nBRIEF-END"
	next, _ = m.Update(tea.PasteMsg{Content: value})
	m = sized(next.(model), 44, 25)
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	m = next.(model)
	assertVisibleText(t, m, "BRIEF-END")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	m = next.(model)
	assertVisibleText(t, m, "START")
	if got := m.form.brief.Value(); got != value {
		t.Fatalf("brief changed after navigation: %q", got)
	}
}

// assertVisibleText checks the rendered terminal, including the surrounding layout.
func assertVisibleText(t *testing.T, m model, text string) {
	t.Helper()
	if !strings.Contains(ansi.Strip(m.View().Content), text) {
		t.Fatalf("expected %q in the %d-column view", text, m.width)
	}
}
