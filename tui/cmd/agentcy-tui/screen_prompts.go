package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	inviteBoxWidth = 76
	openInviteCard = "\x00open-invite"
)

// inviteState holds the invite window that lists the join prompts still to paste.
type inviteState struct {
	open     bool
	selected int
	// copied holds the folded names whose prompt was copied while this chat is open.
	copied map[string]bool
	// viewing shows the selected prompt alone, so the terminal can select all of it.
	viewing bool
}

// openInvite shows the invite window and selects a slot by name when it is given.
func (m model) openInvite(name string) model {
	m.inviteWindow.open = true
	m.inviteWindow.viewing = false
	if m.inviteWindow.copied == nil {
		m.inviteWindow.copied = map[string]bool{}
	}
	slots := m.promptSlots()
	for index, slot := range slots {
		if name != "" && foldName(slot) == foldName(name) {
			m.inviteWindow.selected = index
		}
	}
	m.inviteWindow.selected = min(m.inviteWindow.selected, max(len(slots)-1, 0))
	return m
}

// hasOpenInvite reports whether the open conversation currently has an active shared invite.
func (m model) hasOpenInvite() bool {
	if m.chat.loaded {
		return m.chat.view.Status.OpenInvite
	}
	_, found := m.knownOpenInvite()
	return found
}

// knownOpenInvite returns the shared open-invite prompt this session received for the open chat.
func (m model) knownOpenInvite() (OpenInviteInvitation, bool) {
	invitation, found := m.openInvites[m.chat.id]
	return invitation, found
}

// promptSlots returns the open-invite card (when enabled) followed by manual slots that have
// not joined: invited members without a fresh-run launch, in team order.
func (m model) promptSlots() []string {
	if m.chat.loaded && len(m.chat.view.Status.Members) > 0 && !m.chat.view.Status.Open {
		return nil
	}
	var names []string
	if m.hasOpenInvite() {
		names = append(names, openInviteCard)
	}
	for _, name := range m.slotNames() {
		member := m.chat.view.Status.Members[name]
		if member.State == "invited" && member.LaunchState == "" {
			names = append(names, name)
		}
	}
	return names
}

// knownInvitation returns the join prompt this session received for a slot.
func (m model) knownInvitation(name string) (JoinInvitation, bool) {
	invitation, found := m.invitations[m.chat.id][foldName(name)]
	return invitation, found
}

// selectedPrompt returns the join prompt of the selected slot when this session knows it.
func (m model) selectedPrompt() (string, bool) {
	slots := m.promptSlots()
	if len(slots) == 0 {
		return "", false
	}
	name := slots[min(m.inviteWindow.selected, len(slots)-1)]
	if name == openInviteCard {
		invitation, found := m.knownOpenInvite()
		return invitation.JoinPrompt, found
	}
	invitation, found := m.knownInvitation(name)
	return invitation.JoinPrompt, found
}

// promptViewKey handles a key while one prompt shows alone: c copies it, other keys go back.
func (m model) promptViewKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "c":
		prompt, _ := m.selectedPrompt()
		return m, m.copyCmd(clean(prompt), func(err error) tea.Msg {
			return textCopiedMsg{label: "the prompt", err: err}
		})
	case "esc", "enter", "q", "v":
		m.inviteWindow.viewing = false
	}
	return m, nil
}

// promptView draws the selected prompt alone, wrapped at spaces and without borders or mouse
// capture, so a terminal selection copies the whole prompt and nothing else.
func (m model) promptView() tea.View {
	prompt, _ := m.selectedPrompt()
	width := max(m.width-2, 20)
	lines := []string{"", ansi.Wordwrap(clean(prompt), width, ""), ""}
	lines = append(lines, dimStyle.Render(fmt.Sprintf("Select the text with your mouse. %s copy · %s back",
		accentStyle.Render("c"), accentStyle.Render("esc"))))
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

// inviteKey handles a key while the invite window shows.
func (m model) inviteKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.inviteWindow.viewing {
		return m.promptViewKey(msg)
	}
	slots := m.promptSlots()
	switch msg.String() {
	case "v":
		if _, found := m.selectedPrompt(); !found {
			return m.inform("No prompt to show. Press r for a new code."), nil
		}
		m.inviteWindow.viewing = true
		return m, nil
	case "esc", "enter", "q":
		m.inviteWindow.open = false
		return m, nil
	case "up", "k":
		m.inviteWindow.selected = max(m.inviteWindow.selected-1, 0)
	case "down", "j":
		m.inviteWindow.selected = min(m.inviteWindow.selected+1, max(len(slots)-1, 0))
	case "c":
		return m.copyInviteSlot(min(m.inviteWindow.selected, len(slots)-1))
	case "r":
		if len(slots) == 0 {
			return m, nil
		}
		name := slots[min(m.inviteWindow.selected, len(slots)-1)]
		if name == openInviteCard {
			return m.inform("Rotating the open invite code."), m.setOpenInvite(true)
		}
		return m.inform("Getting a new code for " + cleanLine(name) + "."), m.invite(name)
	case "o":
		if m.chat.loaded && !m.chat.view.Status.Open {
			return m.showError("This chat is closed."), nil
		}
		enable := !m.hasOpenInvite()
		if enable {
			return m.inform("Enabling open invite."), m.setOpenInvite(true)
		}
		return m.inform("Disabling open invite."), m.setOpenInvite(false)
	}
	return m, nil
}

// copyInviteSlot selects and copies the requested card. The selection moves on only after
// the clipboard reports success (see onCopied).
func (m model) copyInviteSlot(slot int) (tea.Model, tea.Cmd) {
	slots := m.promptSlots()
	if slot < 0 || slot >= len(slots) {
		return m, nil
	}
	m.inviteWindow.selected = slot
	name := slots[slot]
	if name == openInviteCard {
		if _, found := m.knownOpenInvite(); !found {
			return m.inform("Open invite is active from another session. Press r to rotate and get a prompt."), nil
		}
		return m.copyOpenPrompt()
	}
	return m.copySlotPrompt(name)
}

// copySlotPrompt copies a slot's join prompt. When this session has none, as in a chat an
// agent created, it asks for a new code first and copies the prompt when it arrives.
func (m model) copySlotPrompt(name string) (tea.Model, tea.Cmd) {
	if _, found := m.knownInvitation(name); found {
		return m.copyPrompt(name)
	}
	key := inviteCopyKey(name)
	if m.inviteWindow.copied[key] {
		// The code is on its way. A second request would make it useless.
		return m, nil
	}
	m = m.markCopied(key)
	request := InviteRequest{Directory: m.directory, Conversation: m.chat.id, Name: name}
	return m.inform("Getting a new code for " + cleanLine(name) + "."), m.sendInvite(request, name)
}

// markCopied marks a card as copied. The mark is removed when the copy fails.
func (m model) markCopied(key string) model {
	if m.inviteWindow.copied == nil {
		m.inviteWindow.copied = map[string]bool{}
	}
	m.inviteWindow.copied[key] = true
	return m
}

// copyNextInviteSlot copies the first card not yet copied, starting at the selected card.
func (m model) copyNextInviteSlot() (tea.Model, tea.Cmd) {
	slot := m.nextUncopiedSlot(m.inviteWindow.selected)
	if slot < 0 {
		return m.inform("Every prompt is copied. Select a card and press c to copy it again."), nil
	}
	return m.copyInviteSlot(slot)
}

// nextUncopiedSlot returns the first card at or after from, wrapping around, whose prompt is
// not copied yet, or -1 when there is none. It skips an open invite from another session: a new
// shared code would replace the one already handed out, so only the user rotates it.
func (m model) nextUncopiedSlot(from int) int {
	slots := m.promptSlots()
	for offset := range slots {
		slot := (max(from, 0) + offset) % len(slots)
		if _, found := m.knownOpenInvite(); slots[slot] == openInviteCard && !found {
			continue
		}
		if !m.inviteWindow.copied[inviteCopyKey(slots[slot])] {
			return slot
		}
	}
	return -1
}

// inviteSlotIndex returns the card index of the named slot, or -1.
func (m model) inviteSlotIndex(name string) int {
	key := inviteCopyKey(name)
	for index, slot := range m.promptSlots() {
		if inviteCopyKey(slot) == key {
			return index
		}
	}
	return -1
}

// inviteCopyKey returns the key a card uses in the copied set.
func inviteCopyKey(name string) string {
	if name == openInviteCard {
		return openInviteCard
	}
	return foldName(name)
}

// copyOpenPrompt copies the shared open-invite prompt to the clipboard.
func (m model) copyOpenPrompt() (tea.Model, tea.Cmd) {
	invitation, _ := m.knownOpenInvite()
	m = m.markCopied(openInviteCard)
	return m, m.copyCmd(clean(invitation.JoinPrompt), func(err error) tea.Msg {
		return copiedMsg{name: openInviteCard, err: err}
	})
}

// copyPrompt copies a slot's join prompt to the clipboard and marks it as copied.
func (m model) copyPrompt(name string) (model, tea.Cmd) {
	invitation, _ := m.knownInvitation(name)
	m = m.markCopied(inviteCopyKey(name))
	return m, m.copyCmd(clean(invitation.JoinPrompt), func(err error) tea.Msg {
		return copiedMsg{name: name, err: err}
	})
}

// onCopied reports the clipboard result. On success the selection moves to the next card not
// yet copied; on failure it returns to the failed card, so Copy next tries it again.
func (m model) onCopied(msg copiedMsg) model {
	key := inviteCopyKey(msg.name)
	slot := m.inviteSlotIndex(msg.name)
	if msg.err != nil {
		delete(m.inviteWindow.copied, key)
		if slot >= 0 {
			m.inviteWindow.selected = slot
		}
		return m.showError("Not copied: " + msg.err.Error())
	}
	if next := m.nextUncopiedSlot(slot + 1); slot >= 0 && next >= 0 {
		m.inviteWindow.selected = next
	}
	what := "the prompt for " + cleanLine(msg.name)
	next := ". Paste it into its chat."
	if msg.name == openInviteCard {
		what = "the shared open-invite prompt"
		next = ". Paste it into any chat to join."
	}
	// A popup would cover the invite window and its Copy next button.
	switch {
	case !m.inviteWindow.open:
		return m.showCopied(what)
	case m.clipboard == nil:
		return m.inform("Asked the terminal to copy " + what + ".")
	}
	return m.inform("Copied " + what + next)
}

// drawInvite draws the invite window over the main view.
func (m model) drawInvite(body []string) []string {
	box, row, col, _ := m.inviteLayout(len(body))
	return overlay(body, box, row, col, m.width)
}

// inviteButtons renders the controls below the prompt cards.
func (m model) inviteButtons() (string, []span) {
	if m.nextUncopiedSlot(m.inviteWindow.selected) < 0 {
		return m.buttons(button{id: "done", label: "Done", primary: true})
	}
	return m.buttons(button{id: "done", label: "Done"}, button{id: "copy-next", label: "Copy next", primary: true})
}

// inviteLayout builds the invite window and places it on a body of the given height. slotOf
// gives the prompt slot index drawn on each box row, or -1.
func (m model) inviteLayout(bodyHeight int) (box []string, row int, col int, slotOf []int) {
	width := min(inviteBoxWidth, m.width-4)
	inner := width - 4
	slots := m.promptSlots()
	launched := 0
	for _, name := range m.slotNames() {
		member := m.chat.view.Status.Members[name]
		if member.State != "retired" && member.LaunchState != "" {
			launched++
		}
	}

	named := len(slots)
	hint := "Press o to let workers choose their names."
	if len(slots) > 0 && slots[0] == openInviteCard {
		named--
		hint = "Open invite is reusable. Press o to disable."
	}
	lines := []string{
		brightStyle.Render("Join prompts · v to select text"),
		dimStyle.Render(fmt.Sprintf("%d named invites pending · %d plugin runs", named, launched)),
		dimStyle.Render(hint),
		dimStyle.Render("Named codes work once and expire in one hour."),
	}
	if m.clipboard == nil {
		lines = append(lines, warnStyle.Render("Copies are not confirmed. If paste is empty, press v to select."))
	}
	switch {
	case !m.chat.loaded:
		lines = append(lines, dimStyle.Render("Loading the slots."), "")
	case len(slots) == 0:
		lines = append(lines, okStyle.Render("✓")+textStyle.Render(" Every slot has joined or runs from a plugin."), "")
	}
	// Reserve rows for the border, the footer, and at least one card when it fits.
	reserved := 3
	if len(slots) > 0 {
		reserved += 3
	}
	lines = lines[:min(len(lines), max(bodyHeight-reserved, 0))]
	lineSlot := make([]int, len(lines))
	for index := range lineSlot {
		lineSlot[index] = -1
	}
	selected := min(m.inviteWindow.selected, len(slots)-1)
	visible := min(len(slots), max(bodyHeight-len(lines)-3, 0)/3)
	first := scrollFirst(len(slots), selected, visible)
	for index := first; index < first+visible; index++ {
		card := m.inviteCard(index, slots[index], index == selected, inner)
		lines = append(lines, card...)
		lineSlot = append(lineSlot, index, index, -1)
	}
	footer, _ := m.inviteButtons()
	lines = append(lines, footer)
	lineSlot = append(lineSlot, -1)

	box = []string{accentStyle.Render("┌" + strings.Repeat("─", width-2) + "┐")}
	slotOf = []int{-1}
	for index, line := range lines {
		box = append(box, fill(accentStyle.Render("│")+" "+pad(line, inner)+" "+accentStyle.Render("│"), width, colorBar))
		slotOf = append(slotOf, lineSlot[index])
	}
	box = append(box, accentStyle.Render("└"+strings.Repeat("─", width-2)+"┘"))
	slotOf = append(slotOf, -1)
	row = max((bodyHeight-len(box))/3, 0)
	col = max((m.width-width)/2, 0)
	return box, row, col, slotOf
}

// inviteCopyButton keeps the rendered label and its mouse target the same width.
func (m model) inviteCopyButton(index int, name string) (string, []span) {
	label := "Copy"
	if m.inviteWindow.copied[inviteCopyKey(name)] {
		label = "Copy again"
	}
	return m.buttons(button{id: fmt.Sprintf("card:%d", index), label: label})
}

// inviteCard draws a prompt preview and leaves space for its copy control.
func (m model) inviteCard(index int, name string, selected bool, inner int) []string {
	action, _ := m.inviteCopyButton(index, name)
	copyKey := inviteCopyKey(name)
	mark := "  "
	if m.inviteWindow.copied[copyKey] {
		mark = okStyle.Render("✓ ")
		if m.clipboard == nil {
			mark = warnStyle.Render("? ")
		}
	}
	if selected && !m.inviteWindow.copied[copyKey] {
		mark = accentStyle.Render("› ")
	}
	var title, prompt string
	if name == openInviteCard {
		title = mark + accentStyle.Render("Open invite") + " " + dimStyle.Render("anyone (reusable)")
		prompt = dimStyle.Render("Active from another session. Press r to rotate and get a prompt.")
		if invitation, found := m.knownOpenInvite(); found {
			prompt = textStyle.Render(cleanLine(invitation.JoinPrompt))
		}
	} else {
		member := m.chat.view.Status.Members[name]
		title = mark + roleStyle(member.Role).Render(cleanLine(name)) + " " + dimStyle.Render(member.Role)
		prompt = dimStyle.Render("No prompt in this session. Copy gets a new code.")
		if invitation, found := m.knownInvitation(name); found {
			prompt = textStyle.Render(cleanLine(invitation.JoinPrompt))
		}
	}
	titleWidth := max(inner-ansi.StringWidth(action)-1, 0)
	title = pad(title, titleWidth)
	card := []string{title + " " + action, "  " + pad(prompt, inner-2), ""}
	for row := range card[:2] {
		switch {
		case selected:
			card[row] = fill(card[row], inner, colorSelect)
		case m.hover == fmt.Sprintf("cardrow:%d", index):
			card[row] = fill(card[row], inner, colorBand)
		}
	}
	return card
}
