package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// mainHelp returns the key hints for the bottom bar of the main screen.
func (m model) mainHelp() []hint {
	mouse := hint{"ctrl+o", m.mouseHint()}
	switch {
	case m.screen == screenHome:
		return append([]hint{{"↑↓", "choose"}, {"⏎", "open"}, {"n", "new chat"}}, append(m.listHints(), mouse, hint{"q", "quit"})...)
	case m.inviteWindow.open:
		return []hint{{"c", "copy and go to next"}, {"v", "view to select"}, {"↑↓", "select"}, {"r", "new code"}, {"o", "open invite"}, {"esc", "done"}}
	case m.chat.closing:
		return []hint{{"⏎", "close the chat"}, {"esc", "cancel"}}
	case m.chat.retiring != "":
		return []hint{{"⏎", "retire member"}, {"esc", "cancel"}}
	case m.chat.focus == focusTeam:
		return []hint{{"↑↓", "member"}, {"p", "ping"}, {"c", "copy prompt"}, {"r", "new code"}, {"i", "invite"},
			{"l", "launch"}, {"m", "make lead"}, {"e", "rename"}, {"g", "member goal"}, {"G", "team goal"}, {"d", "retire"}, {"a", m.archivedHint()}, {"x", "close chat"}, {"tab", "chat list"}}
	case m.chat.focus == focusList:
		return append([]hint{{"↑↓", "choose"}, {"⏎", "open"}, {"n", "new chat"}}, append(m.listHints(), hint{"tab", "message"}, mouse)...)
	case m.chat.tab == tabTasks:
		return []hint{{"↑↓", "select"}, {"⏎", "jump to chat"}, {"f", "filter"}, {"pgdn", "scroll details"},
			{"ctrl+t", "chat"}, {"tab", "team"}, mouse}
	}
	if len(m.mentionCandidates()) > 0 {
		return []hint{{"tab", "complete name"}, {"↑↓", "choose name"}, {"esc", "hide names"}, mouse}
	}
	hints := []hint{{"⏎", "send"}}
	if m.chatFocusShown(focusList) {
		hints = append(hints, hint{"esc", "chat list"})
	}
	return append(hints, hint{workplacesKey, "workplaces"}, hint{"ctrl+t", "tasks"}, hint{"tab", "team"},
		hint{"ctrl+p", "join prompts"}, hint{"ctrl+x", "close chat"}, hint{"ctrl+g", "concepts"}, hint{openFilesKey, "open file"},
		hint{"↑↓", "scroll"}, mouse)
}

// archivedHint names what the a key does to the ARCHIVED section of the team panel.
func (m model) archivedHint() string {
	if m.archivedCollapsed {
		return "show archived"
	}
	return "hide archived"
}

// listHints returns the search, archive, rename, view and folder hints of the chat list.
func (m model) listHints() []hint {
	folders := hint{"f", m.foldersHint()}
	if m.list.archived {
		return []hint{{"/", "search"}, {"a", "unarchive"}, {"e", "rename"}, {"v", "active chats"}, folders, {"w", "workplaces"}, {"c", "cores"}, {"s", "station"}}
	}
	return []hint{{"/", "search"}, {"a", "archive"}, {"e", "rename"}, {"v", "archived chats"}, folders, {"w", "workplaces"}, {"c", "cores"}, {"s", "station"}}
}

// foldersHint names what the folder key shows next.
func (m model) foldersHint() string {
	if m.allFolders {
		return "this folder"
	}
	return "all folders"
}

// mouseHint names what ctrl+o does now.
func (m model) mouseHint() string {
	if m.mouseOff {
		return "mouse on"
	}
	return "mouse off"
}

// chatView draws the header, the active tab (transcript or tasks), and the composer on Chat.
func (m model) chatView(width int, height int) []string {
	header := m.chatHeader(width)
	if m.chat.tab == tabTasks {
		contentHeight := max(height-len(header), 1)
		return append(header, m.tasksView(width, contentHeight)...)
	}
	footer := m.composer(width)
	transcriptHeight := max(height-len(header)-len(footer), 1)
	lines := append(header, m.transcriptWithScrollbar(width, transcriptHeight)...)
	for len(lines) < height-len(footer) {
		lines = append(lines, "")
	}
	return append(lines, footer...)
}

// chatHeaderHeight returns the number of rows chatHeader occupies without rendering ANSI buttons or rules.
func (m model) chatHeaderHeight(width int) int {
	view := m.chat.view
	header := m.headerLayout(width)
	shown := header.title
	rest := view.Brief
	if first, after, found := strings.Cut(view.Brief, "\n"); found && shown == cleanLine(first) {
		rest = after
	}
	extra := 0
	if shown != strings.TrimSpace(clean(view.Brief)) && strings.TrimSpace(rest) != "" {
		extra = min(len(wrapLines(rest, width-2, " ")), maxBriefLines)
	}
	if view.Status.Goal != "" {
		extra++
	}
	return 3 + extra
}

// chatHeader draws the title, a state badge and the start of the brief.
func (m model) chatHeader(width int) []string {
	view := m.chat.view
	header := m.headerLayout(width)
	left := " " + brightStyle.Render(header.title) + "  " + header.state
	if header.detail != "" {
		left += "  " + dimStyle.Render(header.detail)
	}
	actions := ""
	if header.actions {
		actions, _ = m.headerButtons()
	}
	gap := max(width-1-ansi.StringWidth(left)-ansi.StringWidth(actions), 1)
	lines := []string{left + strings.Repeat(" ", gap) + actions}
	shown := header.title
	// Under the title, show the part of the brief the title line does not already hold.
	rest := view.Brief
	if first, after, found := strings.Cut(view.Brief, "\n"); found && shown == cleanLine(first) {
		rest = after
	}
	if shown != strings.TrimSpace(clean(view.Brief)) && strings.TrimSpace(rest) != "" {
		brief := wrapLines(rest, width-2, " ")
		if len(brief) > maxBriefLines {
			brief = brief[:maxBriefLines]
			last := brief[maxBriefLines-1]
			brief[maxBriefLines-1] = ansi.Truncate(last, width-3, "") + "…"
		}
		for _, line := range brief {
			lines = append(lines, dimStyle.Render(line))
		}
	}
	if goal := goalHeaderLine(view.Status.Goal, view.Status.GoalState, width); goal != "" {
		lines = append(lines, goal)
	}
	tabs, _ := m.chatTabButtons()
	row := " " + tabs
	// The ID button has priority; the folder label takes the columns left between the tabs
	// and the ID, with two spaces before the ID.
	idButton, _ := m.chatIDButton(width)
	folderWidth := width - 1 - ansi.StringWidth(row) - ansi.StringWidth(idButton)
	if idButton != "" {
		folderWidth -= 2
	}
	row += m.headerFolder(folderWidth)
	if idButton != "" {
		row += strings.Repeat(" ", width-1-ansi.StringWidth(row)-ansi.StringWidth(idButton)) + idButton
	}
	lines = append(lines, row)
	return append(lines, rule(width))
}

// headerFolder right-aligns the chat's folder within width columns when it is not this UI's
// folder. A chat without a folder, or from an older core that sends none, shows nothing.
func (m model) headerFolder(width int) string {
	directory := m.chat.view.Directory
	if directory == "" || directory == m.directory || width < 12 {
		return ""
	}
	folder := "in " + folderLabel(directory, m.home, width-5)
	return strings.Repeat(" ", width-ansi.StringWidth(folder)) + dimStyle.Render(folder)
}

// chatIDButton draws the conversation ID as a button that copies it, at the right end of
// the tab row. It returns nothing when the row is too narrow to hold it.
func (m model) chatIDButton(width int) (string, []span) {
	if m.chat.id == "" {
		return "", nil
	}
	tabs, _ := m.chatTabButtons()
	text, spans := m.buttons(button{id: "copy-id", label: "ID " + cleanLine(m.chat.id)})
	if width-1-(1+ansi.StringWidth(tabs))-ansi.StringWidth(text) < 2 {
		return "", nil
	}
	return text, spans
}

// headerParts is what fits on the header line: the title as shown, the state badge, the
// detail text and whether the action buttons show.
type headerParts struct {
	title   string
	state   string
	detail  string
	actions bool
}

// minTitleWidth is the narrowest title the header keeps before it drops other parts.
const minTitleWidth = 20

// headerLayout decides what fits on the header line. The detail gives way first, then the
// action buttons, so the title stays readable.
func (m model) headerLayout(width int) headerParts {
	view := m.chat.view
	parts := headerParts{title: chatTitle(view), state: badge("OPEN", colorOK)}
	switch {
	case !m.chat.loaded:
		parts.state, parts.title = badge("LOADING", colorDim), "Loading the chat"
	case view.Archived:
		parts.state = badge("ARCHIVED", colorDim)
	case !view.Status.Open:
		parts.state = badge("CLOSED", colorDim)
	case view.Status.Paused:
		parts.state = badge("PAUSED", colorWarn)
	}
	count := len(m.chat.messages)
	if view.TotalMessages != nil {
		count = *view.TotalMessages
	}
	detail := fmt.Sprintf("%d messages", count)
	if view.Created != nil {
		detail = "started " + time.Unix(*view.Created, 0).Format("15:04") + " · " + detail
	}
	actions, _ := m.headerButtons()
	base := width - 6 - ansi.StringWidth(parts.state)
	actionsWidth := 0
	if actions != "" {
		actionsWidth = ansi.StringWidth(actions) + 2
	}
	room := base - actionsWidth - ansi.StringWidth(detail) - 2
	switch {
	case room >= minTitleWidth || (actions == "" && room >= 10):
		parts.detail, parts.actions = detail, actions != ""
	case base-actionsWidth >= minTitleWidth:
		room, parts.actions = base-actionsWidth, actions != ""
	default:
		room = base
	}
	parts.title = ansi.Truncate(parts.title, max(room, 10), "…")
	return parts
}

// chatTitle returns the title the core sent. A core from before titles sends none, so the
// first line of the brief stands in.
func chatTitle(view ConversationView) string {
	if view.Title != "" {
		return cleanLine(view.Title)
	}
	return cleanLine(strings.SplitN(view.Brief, "\n", 2)[0])
}

// headerButtons draws the chat actions at the right end of the header. A closed chat can
// be reopened or moved to the archive and back, and a paused chat resumed.
func (m model) headerButtons() (string, []span) {
	switch {
	case !m.chat.loaded:
		return "", nil
	case m.chat.view.Archived:
		return m.buttons(button{id: "reopen", label: "Reopen"}, button{id: "archive", label: "Unarchive"})
	case !m.chat.view.Status.Open:
		return m.buttons(button{id: "reopen", label: "Reopen"}, button{id: "archive", label: "Archive"})
	case m.chat.view.Status.Paused:
		return m.buttons(button{id: "resume", label: "Resume", primary: true}, button{id: "close", label: "Close chat"})
	}
	return m.buttons(button{id: "prompts", label: "Join prompts"}, button{id: "close", label: "Close chat"})
}

// sendButton draws the button at the right end of the message line.
func (m model) sendButton() (string, []span) {
	return m.buttons(button{id: "send", label: "Send ⏎", primary: strings.TrimSpace(m.chat.input.Value()) != ""})
}

// composer draws the message line with a hint that says what enter will send.
func (m model) composer(width int) []string {
	marker := dimStyle.Render("›")
	if m.chat.focus == focusInput {
		marker = accentStyle.Render("›")
	}
	send, _ := m.sendButton()
	hint := dimStyle.Render(m.inputPreview())
	if candidates := m.mentionCandidates(); len(candidates) > 0 {
		hint = m.mentionLine(candidates, width-3)
	}
	return []string{
		rule(width),
		pad(" "+marker+" "+m.chat.input.View(), width-1-ansi.StringWidth(send)) + send,
		"   " + hint,
	}
}

// inputPreview describes what the current message line would do.
func (m model) inputPreview() string {
	text := strings.TrimSpace(m.chat.input.Value())
	if !m.chat.view.Status.Open && m.chat.loaded {
		return "This chat is closed. Click Reopen or type /reopen to continue it."
	}
	if m.chat.view.Status.Paused && text == "" {
		return "This chat is paused: its chats cannot post. Click Resume or type /resume to continue it."
	}
	switch {
	case text == "":
		return "⏎ send · @ address one member, tab completes the name · ? ask a question"
	case strings.HasPrefix(text, "/"):
		return "command · /invite Name · /launch Name plugin · /lead Name · /role Name role · /retire Name"
	}
	post, err := parsePost(text, m.chat.view.Status.Members)
	if err != nil {
		return err.Error()
	}
	target := "everyone"
	if post.to != "" {
		target = cleanLine(post.to)
	}
	return post.kind + " to " + target + " · ⏎ send"
}

// transcriptLines returns the cached wrapped lines for the loaded messages and any top banner.
// Per-message lines are retained across pagination and incoming posts so only newly loaded
// messages are wrapped.
func (m model) transcriptLines(width int) []string {
	cache := m.chat.linesCache
	if cache != nil && cache.valid &&
		cache.width == width &&
		cache.highlight == m.chat.highlight &&
		cache.version == m.chat.version &&
		cache.hasOlder == m.chat.hasOlder &&
		cache.loadingOlder == m.chat.loadingOlder {
		return cache.lines
	}
	var perMessage map[int64]cachedMessageLines
	if cache != nil && cache.width == width && cache.highlight == m.chat.highlight && cache.perMessage != nil {
		perMessage = cache.perMessage
	} else {
		perMessage = make(map[int64]cachedMessageLines, len(m.chat.messages))
	}
	members := m.chat.view.Status.Members
	var lines []string
	if m.chat.hasOlder {
		label := "  ↑ Scroll up for older messages"
		if m.chat.loadingOlder {
			label = "  ↑ Loading older messages…"
		}
		lines = append(lines, dimStyle.Render(label))
	}
	for _, message := range m.chat.messages {
		role := members[message.Label].Role
		cached, ok := perMessage[message.ID]
		if !ok || cached.role != role {
			cached = cachedMessageLines{
				role:  role,
				lines: singleMessageLines(message, members, m.chat.tasks.numbers, width, m.chat.highlight),
			}
			perMessage[message.ID] = cached
		}
		lines = append(lines, cached.lines...)
	}
	if cache != nil {
		*cache = transcriptLinesCache{
			valid:        true,
			width:        width,
			highlight:    m.chat.highlight,
			version:      m.chat.version,
			hasOlder:     m.chat.hasOlder,
			loadingOlder: m.chat.loadingOlder,
			lines:        lines,
			perMessage:   perMessage,
		}
	}
	return lines
}

// visibleTranscript returns the transcript lines that fit, honoring the scroll offset.
func (m model) visibleTranscript(width int, height int) []string {
	lines := m.transcriptLines(width)
	if len(lines) == 0 && m.chat.loaded {
		lines = []string{"", " " + dimStyle.Render("No messages yet. The lead posts tasks here once it joins.")}
	}
	hidden := min(m.chat.scroll, max(len(lines)-height, 0))
	end := len(lines) - hidden
	start := max(end-height, 0)
	return lines[start:end]
}

// transcriptWithScrollbar returns the visible transcript with a scrollbar in the last
// column. A transcript that fits the view has no scrollbar.
func (m model) transcriptWithScrollbar(width int, height int) []string {
	visible := m.visibleTranscript(width, height)
	total := len(m.transcriptLines(width))
	if total <= height || width < 2 {
		return visible
	}
	hidden := min(m.chat.scroll, total-height)
	bar := scrollbar(total, height, total-height-hidden)
	out := make([]string, height)
	for row := range out {
		line := ""
		if row < len(visible) {
			line = visible[row]
		}
		out[row] = pad(line, width-1) + bar[row]
	}
	return out
}

// scrollbar draws a vertical bar of height rows for a view that shows rows
// [top, top+height) of total rows.
func scrollbar(total int, height int, top int) []string {
	thumbSize := max(height*height/total, 1)
	thumbTop := 0
	if hiddenRows := total - height; hiddenRows > 0 {
		thumbTop = (top*(height-thumbSize) + hiddenRows/2) / hiddenRows
	}
	bar := make([]string, height)
	for row := range bar {
		if row >= thumbTop && row < thumbTop+thumbSize {
			bar[row] = dimStyle.Render("┃")
		} else {
			bar[row] = borderStyle.Render("│")
		}
	}
	return bar
}

// singleMessageLines renders one message as a header line, wrapped body lines, one line per
// shared file, and a trailing blank line.
func singleMessageLines(message TranscriptMessage, members map[string]MemberStatus, numbers taskNumbers, width int, highlight int64) []string {
	role := members[message.Label].Role
	author := cleanLine(message.Label)
	if role == "human" {
		author = "You"
	}
	header := " " + dimStyle.Render(time.Unix(message.Created, 0).Format("15:04")) + "  " +
		roleStyle(role).Render(author)
	switch {
	case message.ReplyTo != nil:
		header += dimStyle.Render(" ↳ re " + numbers.reference(*message.ReplyTo))
	case message.To != "":
		header += dimStyle.Render(" → " + cleanLine(message.To))
	case role == "human":
		header += dimStyle.Render(" to everyone")
	}
	if label := kindLabel(message, numbers); label != "" {
		header += "  " + label
	}
	body := make([]string, 0, len(message.Files)+1)
	for _, line := range wrapLines(message.Body, width-1, messageIndent) {
		body = append(body, textStyle.Render(line))
	}
	for _, file := range message.Files {
		line, _, _ := fileLine(file, width)
		body = append(body, line)
	}
	lines := make([]string, 0, len(body)+2)
	switch {
	case message.ID == highlight:
		lines = append(lines, fill(accentStyle.Render("▎")+header[1:], width, colorSelect))
		for _, line := range body {
			lines = append(lines, fill(line, width, colorSelect))
		}
	case role == "human":
		lines = append(lines, fill(header, width, colorBand))
		for _, line := range body {
			lines = append(lines, fill(line, width, colorBand))
		}
	default:
		lines = append(lines, header)
		lines = append(lines, body...)
	}
	return append(lines, "")
}

// messageLines draws each message as a header line and its wrapped body, with a blank line
// between messages. The human's messages sit on a band, and the highlighted message on the
// selection color with a marker. Highlighting never changes the number of lines.
func messageLines(messages []TranscriptMessage, members map[string]MemberStatus, numbers taskNumbers, width int, highlight int64) []string {
	var lines []string
	for _, message := range messages {
		lines = append(lines, singleMessageLines(message, members, numbers, width, highlight)...)
	}
	return lines
}

// kindLabel draws the tag for a message kind. Plain notes have none. A task tag shows the
// task's number in the conversation, a handoff tag the message ID.
func kindLabel(message TranscriptMessage, numbers taskNumbers) string {
	kind := cleanLine(message.Kind)
	switch kind {
	case "", "note":
		return ""
	case "task":
		return tag("TASK "+numbers.label(message.ID), colorAccent)
	case "handoff":
		return tag(fmt.Sprintf("HANDOFF #%d", message.ID), colorAccent)
	case "blocker":
		return badge("BLOCKED", colorWarn)
	case "done", "accept":
		return badge(strings.ToUpper(kind), colorOK)
	case "goal":
		return tag("GOAL", colorAccent)
	}
	return tag(strings.ToUpper(kind), colorText)
}
