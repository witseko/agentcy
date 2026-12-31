package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	minContextMenuWidth = 26
	maxContextMenuWidth = 46
)

// contextItem is one selectable operation in the right-click context menu.
type contextItem struct {
	id     string
	label  string
	key    string
	action func(model) (tea.Model, tea.Cmd)
}

// contextMenuState holds the active right-click context menu and its screen anchor.
type contextMenuState struct {
	open     bool
	title    string
	x        int
	y        int
	selected int
	items    []contextItem
}

// textCopiedMsg reports the clipboard result for a context-menu copy operation.
type textCopiedMsg struct {
	label string
	err   error
}

// openContextMenu opens a context menu anchored at screen cell (x, y) when items exist.
func (m model) openContextMenu(title string, x int, y int, items []contextItem) model {
	if len(items) == 0 {
		m.contextMenu = contextMenuState{}
		return m
	}
	m.contextMenu = contextMenuState{
		open:     true,
		title:    cleanLine(title),
		x:        x,
		y:        y,
		selected: 0,
		items:    items,
	}
	return m
}

// closeContextMenu dismisses any open context menu.
func (m model) closeContextMenu() model {
	m.contextMenu = contextMenuState{}
	return m
}

// copyText copies cleaned text to the clipboard and reports a status notice for label.
func (m model) copyText(label string, text string) (tea.Model, tea.Cmd) {
	return m, m.copyCmd(clean(text), func(err error) tea.Msg {
		return textCopiedMsg{label: label, err: err}
	})
}

// onTextCopied shows the result of a context-menu clipboard copy.
func (m model) onTextCopied(msg textCopiedMsg) model {
	if msg.err != nil {
		return m.showError("Not copied: " + msg.err.Error())
	}
	return m.showCopied(cleanLine(msg.label))
}

// prefillComposer switches to the Chat tab input, fills text, and optionally shows a notice.
func (m model) prefillComposer(text string, notice string) (tea.Model, tea.Cmd) {
	m.chat.closing = false
	m.chat.deprecateOnClose = false
	m.chat.retiring = ""
	m.chat.tab = tabChat
	m.chat.input.SetValue(text)
	m.chat.input.CursorEnd()
	next, command := m.setChatFocus(focusInput)
	if notice != "" {
		return next.(model).inform(notice), command
	}
	return next, command
}

// contextMenuHelp returns the bottom-bar key hints while a context menu is open.
func (m model) contextMenuHelp() []hint {
	return []hint{{"↑↓", "select"}, {"⏎", "run"}, {"esc", "close"}}
}

// contextMenuKey handles keyboard navigation and shortcut activation inside an open context menu.
func (m model) contextMenuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc", "q":
		return m.closeContextMenu(), nil
	case "up", "k":
		m.contextMenu.selected = max(m.contextMenu.selected-1, 0)
		return m, nil
	case "down", "j":
		m.contextMenu.selected = min(m.contextMenu.selected+1, max(len(m.contextMenu.items)-1, 0))
		return m, nil
	case "enter":
		return m.runContextItem(m.contextMenu.selected)
	}
	for index, item := range m.contextMenu.items {
		if item.key != "" && item.key == key {
			return m.runContextItem(index)
		}
	}
	return m, nil
}

// runContextItem closes the context menu and executes the chosen item's operation.
func (m model) runContextItem(index int) (tea.Model, tea.Cmd) {
	items := m.contextMenu.items
	m = m.closeContextMenu()
	if index < 0 || index >= len(items) || items[index].action == nil {
		return m, nil
	}
	return items[index].action(m)
}

// clickContextMenu runs a clicked menu item or dismisses the menu when clicking outside it.
func (m model) clickContextMenu(x int, y int) (tea.Model, tea.Cmd) {
	bodyHeight := max(m.height-2, 1)
	box, top, left, itemOf := m.contextMenuLayout(bodyHeight)
	row := y - 1
	width := m.contextMenuWidth()
	inside := row >= top && row < top+len(box) && x >= left && x < left+width
	if !inside {
		return m.closeContextMenu(), nil
	}
	itemIndex := itemOf[row-top]
	if itemIndex < 0 {
		return m, nil
	}
	return m.runContextItem(itemIndex)
}

// contextMenuHoverAt returns the hover id for a pointer position while the context menu is open.
func (m model) contextMenuHoverAt(x int, y int) string {
	if y == m.height-1 {
		return m.zoneAt(x, y)
	}
	bodyHeight := max(m.height-2, 1)
	if index, found := m.contextMenuItemAt(x, y, bodyHeight); found {
		return fmt.Sprintf("context:%d", index)
	}
	return ""
}

// contextMenuItemAt reports which context menu item sits under screen cell (x, y).
func (m model) contextMenuItemAt(x int, y int, bodyHeight int) (int, bool) {
	if !m.contextMenu.open {
		return 0, false
	}
	box, top, left, itemOf := m.contextMenuLayout(bodyHeight)
	row := y - 1
	width := m.contextMenuWidth()
	if row < top || row >= top+len(box) || x < left || x >= left+width {
		return 0, false
	}
	index := itemOf[row-top]
	return index, index >= 0 && index < len(m.contextMenu.items)
}

// drawContextMenu overlays the open context menu onto the screen body.
func (m model) drawContextMenu(body []string) []string {
	box, row, col, _ := m.contextMenuLayout(len(body))
	return overlay(body, box, row, col, m.width)
}

// contextMenuWidth computes the outer box width needed for the current context menu.
func (m model) contextMenuWidth() int {
	inner := ansi.StringWidth(m.contextMenu.title) + 2
	for _, item := range m.contextMenu.items {
		rowWidth := 2 + ansi.StringWidth(cleanLine(item.label))
		if item.key != "" {
			rowWidth += 2 + ansi.StringWidth(item.key)
		}
		inner = max(inner, rowWidth)
	}
	limit := max(min(maxContextMenuWidth, m.width-2), 12)
	return min(max(inner+4, minContextMenuWidth), limit)
}

// contextMenuLayout builds the context menu box and its clamped (row, col) position on body.
func (m model) contextMenuLayout(bodyHeight int) (box []string, row int, col int, itemOf []int) {
	width := m.contextMenuWidth()
	inner := max(width-4, 1)
	box = []string{accentStyle.Render("┌" + strings.Repeat("─", max(width-2, 0)) + "┐")}
	itemOf = []int{-1}
	if m.contextMenu.title != "" {
		header := " " + headStyle.Render(ansi.Truncate(m.contextMenu.title, max(inner-1, 1), "…"))
		box = append(box, fill(accentStyle.Render("│")+" "+pad(header, inner)+" "+accentStyle.Render("│"), width, colorBar))
		itemOf = append(itemOf, -1)
	}
	for index, item := range m.contextMenu.items {
		line := m.contextMenuRow(index, item, inner)
		box = append(box, fill(accentStyle.Render("│")+" "+line+" "+accentStyle.Render("│"), width, colorBar))
		itemOf = append(itemOf, index)
	}
	box = append(box, accentStyle.Render("└"+strings.Repeat("─", max(width-2, 0))+"┘"))
	itemOf = append(itemOf, -1)
	row = min(max(m.contextMenu.y-1, 0), max(bodyHeight-len(box), 0))
	col = min(max(m.contextMenu.x, 0), max(m.width-width, 0))
	return box, row, col, itemOf
}

// contextMenuRow formats one item line inside the context menu box.
func (m model) contextMenuRow(index int, item contextItem, inner int) string {
	selected := index == m.contextMenu.selected
	hovered := m.hover == fmt.Sprintf("context:%d", index)
	marker := "  "
	if selected {
		marker = accentStyle.Render("› ")
	}
	keyText := ""
	keyWidth := 0
	if item.key != "" {
		keyWidth = ansi.StringWidth(item.key) + 2
		keyText = dimStyle.Render(item.key)
		if selected || hovered {
			keyText = keyStyle.Render(item.key)
		}
	}
	labelRoom := max(inner-2-keyWidth, 4)
	label := ansi.Truncate(cleanLine(item.label), labelRoom, "…")
	styledLabel := textStyle.Render(label)
	if selected || hovered {
		styledLabel = brightStyle.Render(label)
	}
	left := marker + styledLabel
	gap := max(inner-ansi.StringWidth(left)-ansi.StringWidth(keyText), 1)
	line := left
	if keyText != "" {
		line += strings.Repeat(" ", gap) + keyText
	}
	switch {
	case selected:
		return fill(line, inner, colorSelect)
	case hovered:
		return fill(line, inner, colorBand)
	default:
		return pad(line, inner)
	}
}

// onRightClick opens a context menu for the item or region under the pointer.
func (m model) onRightClick(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	row := mouse.Y - 1
	bodyHeight := max(m.height-2, 1)
	if row < 0 || row >= bodyHeight {
		return m.closeContextMenu(), nil
	}
	if m.inviteWindow.open {
		return m.rightClickInvite(mouse.X, mouse.Y, row, bodyHeight), nil
	}
	if m.screen == screenNew {
		return m.rightClickForm(mouse.X, mouse.Y, row, bodyHeight)
	}
	switch m.regionAt(mouse.X) {
	case regionList:
		return m.rightClickList(mouse.X, mouse.Y, row, bodyHeight), nil
	case regionTeam:
		return m.rightClickTeam(mouse.X, mouse.Y, row, bodyHeight)
	case regionCenter:
		return m.rightClickCenter(mouse.X, mouse.Y, row, bodyHeight), nil
	}
	return m.closeContextMenu(), nil
}

// readCommand returns the shell command that prints a conversation, for pasting into an
// agent that has a shell but no agentcy MCP connection. The core finds the conversation
// from its ID, so the command works from any folder.
func readCommand(conversation string) string {
	return "agentcy show " + shellQuote(conversation)
}

// shellQuote quotes text for a POSIX shell. Text made only of safe characters stays as is.
func shellQuote(text string) string {
	safe := text != ""
	for _, character := range text {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+:@,", character) {
			safe = false
			break
		}
	}
	if safe {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// pauseItem is the menu item that pauses an open chat, or resumes it when it is paused.
// scope prefixes the item ID with the menu it belongs to.
func (m model) pauseItem(scope, conversation string, paused bool) contextItem {
	if paused {
		return contextItem{
			id: scope + ":resume", label: "Resume chat",
			action: func(m model) (tea.Model, tea.Cmd) { return m.pauseChat(conversation, "", false) },
		}
	}
	return contextItem{
		id: scope + ":pause", label: "Pause chat",
		action: func(m model) (tea.Model, tea.Cmd) { return m.pauseChat(conversation, "", true) },
	}
}
