package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// workplacesFake returns an operator with two workplaces in real folders and no chats.
func workplacesFake(t *testing.T) (*fakeOperator, string, string) {
	t.Helper()
	first, second := filepath.Join(t.TempDir(), "alpha"), filepath.Join(t.TempDir(), "beta")
	for _, folder := range []string{first, second} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	activity := int64(1_700_000_000)
	fake := &fakeOperator{stores: WorkplaceList{Stores: []Workplace{
		{Key: "a", Directory: first, Conversations: 3, LastActivity: &activity},
		{Key: "b", Directory: second, Conversations: 1, LastActivity: &activity},
	}}}
	return fake, first, second
}

// started returns the UI as main starts it in directory.
func started(t *testing.T, fake *fakeOperator, directory string, width int) model {
	t.Helper()
	m := sized(newModel(fake, directory), width, 30)
	m.workplaces.openWhenEmpty = true
	return drive(t, m, m.Init())
}

// pressDriven sends a key and runs the commands it returns.
func pressDriven(t *testing.T, m model, key string) model {
	t.Helper()
	m, command := press(t, m, key)
	return drive(t, m, command)
}

func TestAFolderWithoutChatsStartsOnTheWorkplaces(t *testing.T) {
	fake, _, _ := workplacesFake(t)

	m := started(t, fake, "/home/user/.agentcy", 120)

	if m.screen != screenWorkplaces {
		t.Fatalf("screen %v, want the workplaces for a folder without chats", m.screen)
	}
	view := m.View().Content
	for _, want := range []string{"WORKPLACES (2)", "alpha", "beta", "3 chats", "1 chat "} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q", want)
		}
	}
}

func TestAFolderWithChatsStartsOnItsChatsWithoutAskingForStores(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	fake.list = ConversationList{Conversations: []ConversationSummary{{Conversation: "c", Title: "Here", Open: true}}}
	fake.storesErr = &CoreError{Message: invalidArgumentsError}

	m := started(t, fake, "/work", 120)

	if m.screen != screenHome || m.popup.kind != popupNone {
		t.Fatalf("screen %v popup %v, want the chats of the folder and no error", m.screen, m.popup.kind)
	}
}

func TestWorkplacesShowOnANarrowTerminal(t *testing.T) {
	fake, _, _ := workplacesFake(t)

	m := started(t, fake, "/start", 60)

	if view := m.View().Content; !strings.Contains(view, "alpha") || !strings.Contains(view, "beta") {
		t.Fatalf("narrow view lacks the workplaces:\n%s", view)
	}
}

func TestEnterShowsTheChatsOfTheSelectedWorkplace(t *testing.T) {
	fake, _, second := workplacesFake(t)
	m := started(t, fake, "/start", 120)

	m, _ = press(t, m, "down")
	m = pressDriven(t, m, "enter")

	if m.screen != screenHome || m.directory != second || m.allFolders {
		t.Fatalf("screen %v directory %q all folders %v, want the chats of %s", m.screen, m.directory, m.allFolders, second)
	}
	if last := fake.lists[len(fake.lists)-1]; last.Directory != second || last.All {
		t.Fatalf("last list request %+v, want the chats of %s", last, second)
	}
}

func TestSwitchingWorkplaceDropsTheOpenChatAndSearch(t *testing.T) {
	fake, first, _ := workplacesFake(t)
	fake.list = ConversationList{Conversations: []ConversationSummary{{Conversation: "c", Title: "Here", Open: true}}}
	m := started(t, fake, "/work", 120)
	m = pressDriven(t, m, "enter")
	m.search.query, m.search.searched = "old", true
	m, _ = press(t, m, "tab")
	m, _ = press(t, m, "tab")

	m = pressDriven(t, m, "w")
	m = pressDriven(t, m, "n")
	m, _ = press(t, m, "esc")

	if m.screen != screenHome || m.chat.id != "" || m.directory != first || m.search.searched {
		t.Fatalf("screen %v chat %q directory %q searched %v, want the chat list of %s with nothing from /work",
			m.screen, m.chat.id, m.directory, m.search.searched, first)
	}
}

func TestWFromAnOpenChatReturnsToIt(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	fake.list = ConversationList{Conversations: []ConversationSummary{{Conversation: "c", Title: "Here", Open: true}}}
	m := started(t, fake, "/work", 120)
	m = pressDriven(t, m, "enter")
	m, _ = press(t, m, "tab")
	m, _ = press(t, m, "tab")

	m = pressDriven(t, m, "w")
	if m.screen != screenWorkplaces {
		t.Fatalf("screen %v, want the workplaces", m.screen)
	}
	m = pressDriven(t, m, "esc")

	if m.screen != screenChat || m.chat.id != "c" || m.directory != "/work" {
		t.Fatalf("screen %v chat %q directory %q, want chat c in /work", m.screen, m.chat.id, m.directory)
	}
}

func TestAWorkplaceWhoseFolderIsGoneStaysOnTheList(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	fake.stores.Stores[0].Directory = filepath.Join(t.TempDir(), "missing")
	m := started(t, fake, "/start", 120)

	m = pressDriven(t, m, "enter")

	if m.screen != screenWorkplaces || m.directory != "/start" || m.popup.kind != popupError {
		t.Fatalf("screen %v directory %q popup %v, want an error on the workplaces", m.screen, m.directory, m.popup.kind)
	}
}

func TestClickingAWorkplaceShowsItsChats(t *testing.T) {
	fake, _, second := workplacesFake(t)
	m := started(t, fake, "/start", 120)

	// The center starts right of the list and its divider. Under the top bar, the workplaces
	// start after three header rows, four rows each.
	center := m.sidebarCols + 1
	m, command := click(t, m, center+4, 1+workplaceHeaderRows+workplaceRows)
	m = drive(t, m, command)

	if m.screen != screenHome || m.directory != second {
		t.Fatalf("screen %v directory %q, want the chats of %s", m.screen, m.directory, second)
	}
}

func TestAnOldCoreLeavesTheWorkplacesWithANotice(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	fake.storesErr = &CoreError{Message: invalidArgumentsError}

	m := started(t, fake, "/start", 120)

	if m.screen != screenHome || m.popup.kind != popupNone || m.status != oldCoreWorkplaces {
		t.Fatalf("screen %v popup %v status %q, want the chat list with the old core notice", m.screen, m.popup.kind, m.status)
	}
}

func TestAListAnswerForThePreviousFolderIsDropped(t *testing.T) {
	m := newModel(&fakeOperator{}, "/new")

	m = m.onList(listMsg{directory: "/old", list: ConversationList{Conversations: []ConversationSummary{{Conversation: "x"}}}})

	if m.list.loaded || len(m.list.items) != 0 {
		t.Fatalf("an answer for /old replaced the list of /new: %+v", m.list)
	}
}

func TestALateEmptyFirstListDoesNotOpenTheWorkplacesAfterTheHumanMovedOn(t *testing.T) {
	m := sized(newModel(&fakeOperator{}, "/start"), 120, 30)
	m.workplaces.openWhenEmpty = true
	m.screen = screenNew

	next, _ := m.Update(listMsg{directory: "/start"})

	if got := next.(model); got.screen != screenNew || got.workplaces.openWhenEmpty {
		t.Fatalf("screen %v openWhenEmpty %v, want the form kept and the start check spent", got.screen, got.workplaces.openWhenEmpty)
	}
}

func TestRefreshKeepsTheSelectionOnTheSameStore(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	m := started(t, fake, "/start", 120)
	m, _ = press(t, m, "down")

	stores := fake.stores.Stores
	fake.stores.Stores = []Workplace{stores[1], stores[0]}
	m = pressDriven(t, m, "r")

	if item, _ := m.selectedWorkplace(); item.Key != "b" {
		t.Fatalf("selected store %q after reorder, want b", item.Key)
	}
}

func TestWorkplacesShowWhichHaveActiveChats(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	active, none := 2, 0
	fake.stores.Stores[0].Open, fake.stores.Stores[1].Open = &active, &none

	view := ansi.Strip(started(t, fake, "/start", 120).View().Content)

	for _, want := range []string{"● 2 active · 3 chats", "no active · 1 chat ·"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
}

func TestDeletingAWorkplaceNeedsY(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	active := 2
	fake.stores.Stores[0].Open = &active
	m := started(t, fake, "/start", 120)

	m = pressDriven(t, m, "d")
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Delete alpha?", "2 active chats will end.", "permanently deletes 3 chats"} {
		if !strings.Contains(view, want) {
			t.Errorf("confirmation lacks %q:\n%s", want, view)
		}
	}
	m = pressDriven(t, m, "enter")
	if len(fake.storeDeletes) != 0 || !m.deletingWorkplace() {
		t.Fatalf("enter deleted %v, want the confirmation to stay", fake.storeDeletes)
	}
	m = pressDriven(t, m, "esc")
	if m.deletingWorkplace() || m.screen != screenWorkplaces {
		t.Fatal("esc did not only cancel the confirmation")
	}

	m = pressDriven(t, m, "d")
	m = pressDriven(t, m, "y")

	if len(fake.storeDeletes) != 1 || fake.storeDeletes[0] != "a" || m.popup.kind != popupSuccess {
		t.Fatalf("deleted %v popup %v, want workplace a deleted", fake.storeDeletes, m.popup)
	}
}

func TestARefusedWorkplaceDeletionShowsTheError(t *testing.T) {
	fake, _, _ := workplacesFake(t)
	fake.deleteErr = &CoreError{Message: "A launched worker is still running"}
	m := started(t, fake, "/start", 120)

	m = pressDriven(t, m, "d")
	m = pressDriven(t, m, "y")

	if m.popup.kind != popupError || !strings.Contains(m.popup.text, "still running") {
		t.Fatalf("popup %+v, want the core's error", m.popup)
	}
}

// folderlessFake returns an operator with one workplace that has no project folder.
func folderlessFake() *fakeOperator {
	return &fakeOperator{stores: WorkplaceList{Stores: []Workplace{
		{Key: strings.Repeat("8a5edab2", 8), Conversations: 1},
	}}}
}

func TestEnterOnAWorkplaceWithoutAFolderShowsTheChatsOfAllFolders(t *testing.T) {
	fake := folderlessFake()
	m := started(t, fake, "/start", 120)

	m = pressDriven(t, m, "enter")

	if m.screen != screenHome || !m.allFolders || m.directory != "/start" || m.popup.kind != popupNone {
		t.Fatalf("screen %v all folders %v directory %q popup %v, want the chats of all folders",
			m.screen, m.allFolders, m.directory, m.popup.kind)
	}
	if last := fake.lists[len(fake.lists)-1]; !last.All {
		t.Fatalf("last list request %+v, want all folders", last)
	}
}

func TestANewChatCannotStartInAWorkplaceWithoutAFolder(t *testing.T) {
	m := started(t, folderlessFake(), "/start", 120)

	m = pressDriven(t, m, "n")

	if m.screen != screenWorkplaces || m.popup.kind != popupError {
		t.Fatalf("screen %v popup %v, want an error on the workplaces", m.screen, m.popup.kind)
	}
}

func TestAWorkplaceWithoutAFolderHasAReadableName(t *testing.T) {
	fake := folderlessFake()

	view := ansi.Strip(started(t, fake, "/start", 120).View().Content)

	for _, want := range []string{folderlessName, "no folder · 8a5edab2"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, fake.stores.Stores[0].Key) {
		t.Errorf("view shows the full key:\n%s", view)
	}
}
