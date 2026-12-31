package main

import (
	"slices"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

const (
	inputPlaceholder = "Message everyone. @Name addresses one member, ? asks a question."
	maxBriefLines    = 2
	scrollPageSize   = 10
	// autoPageThreshold loads the next transcript page when scrolling comes within this many
	// lines of the top or bottom edge of the loaded window.
	autoPageThreshold = 12
	// sendButtonWidth is the width of the Send button and the gap before it.
	sendButtonWidth = 10
	// composerLines is the fixed row count of the bottom composer area.
	composerLines = 3
	// staleMemberIdleSeconds dims the active dot when a member has not contacted the bridge for 10 minutes.
	staleMemberIdleSeconds = 600
	// messageIndent lines a message body up under its author, after the time column.
	messageIndent = "       "
)

// chatFocus names the part of the conversation screen that receives keys.
type chatFocus int

const (
	focusInput chatFocus = iota
	focusTeam
	focusList
)

// roleOrder sorts members in the team panel: leads first, the human last.
var roleOrder = map[string]int{"lead": 0, "co-lead": 1, "worker": 2, "human": 3}

// cachedMessageLines holds the wrapped lines of one message for a given width and author role.
type cachedMessageLines struct {
	role  string
	lines []string
}

// transcriptLinesCache stores the wrapped transcript lines for one width and state version,
// caching individual messages so page loads and new posts do not re-wrap the whole conversation.
type transcriptLinesCache struct {
	valid        bool
	width        int
	highlight    int64
	version      uint64
	hasOlder     bool
	loadingOlder bool
	lines        []string
	perMessage   map[int64]cachedMessageLines
}

// chatState holds the open conversation and the transcript read so far.
type chatState struct {
	id             string
	view           ConversationView
	loaded         bool
	messages       []TranscriptMessage
	cursor         int64
	polling        bool
	refreshPending bool
	tailPending    bool
	loadingOlder   bool
	hasOlder       bool
	hasNewer       bool
	// filesRemovedThrough keeps close-driven expiry across overlapping transcript requests.
	filesRemovedThrough int64
	version             uint64
	linesCache          *transcriptLinesCache
	input               textinput.Model
	// mention is the state of the @Name suggestions under the message line.
	mention mentionState
	summary textinput.Model
	closing bool
	// deprecateOnClose makes the close also end the unfinished tasks as deprecated.
	deprecateOnClose bool
	retiring         string
	focus            chatFocus
	selected         int
	// scroll counts transcript lines hidden below the view. Zero follows the tail.
	scroll int
	// teamScroll is how many lines of the team panel are scrolled off its top. It belongs
	// to the open chat, so another chat opens with its team panel at the top.
	teamScroll int
	// jumping asks the view to scroll to jumpTarget once the initial page has loaded.
	// A jumpTarget of zero is the brief, at the start of the transcript.
	jumping    bool
	jumpTarget int64
	// highlight is the ID of the message a search opened the chat at, or zero.
	highlight int64
	// tab selects between the Chat transcript and the Tasks view.
	tab   chatTab
	tasks tasksState
}

// humanPost is a parsed input line.
type humanPost struct {
	body string
	kind string
	to   string
}

// newChat returns the state for a conversation that has not been read yet.
func newChat(conversation string, width int) chatState {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = inputPlaceholder
	input.CharLimit = maxBriefLength
	summary := textinput.New()
	summary.Prompt = ""
	summary.Placeholder = "Summary for the team (optional)"
	summary.CharLimit = maxBriefLength
	chat := chatState{
		id:         conversation,
		input:      input,
		summary:    summary,
		linesCache: &transcriptLinesCache{},
	}
	chat.resize(width)
	return chat
}

// resize fits the input fields to the center column.
func (c *chatState) resize(width int) {
	resizeTextInput(&c.input, width-6-sendButtonWidth)
}

// updateInput sends a message to the focused input field.
func (c chatState) updateInput(msg tea.Msg) (chatState, tea.Cmd) {
	var command tea.Cmd
	if c.closing {
		c.summary, command = c.summary.Update(msg)
	} else if c.focus == focusInput {
		c.input, command = c.input.Update(msg)
	}
	return c, command
}

// openChat shows a conversation and reads its newest page first.
func (m model) openChat(conversation string) (tea.Model, tea.Cmd) {
	return m.openChatMode(conversation, showTail, 0)
}

// openChatAt opens a conversation at a search target: target 0 opens at the brief (first page),
// and a positive target opens at the page ending at that message ID.
func (m model) openChatAt(conversation string, target int64) (tea.Model, tea.Cmd) {
	mode := showStart
	if target > 0 {
		mode = showJump
	}
	return m.openChatMode(conversation, mode, target)
}

// openChatMode initializes the chat view and fetches its first transcript page.
func (m model) openChatMode(conversation string, mode showMode, target int64) (tea.Model, tea.Cmd) {
	m.screen = screenChat
	_, center, _ := m.columnWidths()
	var numbers taskNumbers
	teamScroll := 0
	if m.chat.id == conversation {
		// Task numbers stay valid when the same chat opens again, as after a jump from the
		// Tasks tab, so the transcript does not show message IDs while they reload. The team
		// panel keeps its scroll too.
		numbers = m.chat.tasks.numbers
		teamScroll = m.chat.teamScroll
	}
	m.chat = newChat(conversation, center)
	m.chat.tasks.numbers = numbers
	m.chat.teamScroll = teamScroll
	if mode == showStart || mode == showJump {
		m.chat.jumping = true
		m.chat.jumpTarget = target
	}
	m.inviteWindow = inviteState{}
	m.status = ""
	for index, item := range m.list.items {
		if item.Conversation == conversation {
			m.selectEntry(index)
			// Opening a closed chat shows it in the CLOSED section.
			m.list.closedExpanded = m.list.closedExpanded || !item.Open
		}
	}
	focus := m.chat.input.Focus()
	var load tea.Cmd
	switch mode {
	case showStart:
		m, load = m.requestShow(showStart, ShowRequest{Directory: m.directory, Conversation: conversation})
	case showJump:
		before := target + 1
		m, load = m.requestShow(showJump, ShowRequest{Directory: m.directory, Conversation: conversation, Before: &before})
	default:
		m, load = m.loadTail()
	}
	return m, tea.Batch(focus, load)
}

// loadTail requests the newest transcript page of the open conversation.
func (m model) loadTail() (model, tea.Cmd) {
	return m.requestShow(showTail, ShowRequest{
		Directory: m.directory, Conversation: m.chat.id, Tail: true,
	})
}

// loadTailRefresh jumps to the newest transcript page, queuing the jump if a poll is in flight.
func (m model) loadTailRefresh() (model, tea.Cmd) {
	if m.chat.polling {
		m.chat.tailPending = true
		return m, nil
	}
	return m.loadTail()
}

// pollChat requests the transcript after the cursor unless a request is in flight.
func (m model) pollChat() (model, tea.Cmd) {
	return m.requestShow(showAfter, ShowRequest{
		Directory: m.directory, Conversation: m.chat.id, After: m.chat.cursor,
	})
}

// pollStatus refreshes header and team status while viewing an older search page without
// disturbing the loaded transcript window.
func (m model) pollStatus() (model, tea.Cmd) {
	return m.requestShow(showStatus, ShowRequest{
		Directory: m.directory, Conversation: m.chat.id, Tail: true,
	})
}

// refreshChat requests fresh state after a mutation or screen return, queuing one follow-up
// if another Show request is already in flight.
func (m model) refreshChat() (model, tea.Cmd) {
	if m.chat.id == "" {
		return m, nil
	}
	if m.chat.polling {
		m.chat.refreshPending = true
		return m, nil
	}
	if !m.chat.loaded {
		return m.loadTail()
	}
	if m.chat.hasNewer {
		return m.pollStatus()
	}
	return m.pollChat()
}

// requestShow sends a forward or initial Show request unless one is already in flight.
func (m model) requestShow(mode showMode, request ShowRequest) (model, tea.Cmd) {
	if m.chat.polling {
		return m, nil
	}
	m.chat.polling = true
	before := int64(0)
	if request.Before != nil {
		before = *request.Before
	}
	client := m.client
	return m, func() tea.Msg {
		view, err := client.Show(request)
		return showMsg{
			conversation: request.Conversation,
			mode:         mode,
			after:        request.After,
			before:       before,
			view:         view,
			err:          err,
		}
	}
}

// loadOlderMessages fetches the page immediately preceding the oldest loaded message.
func (m model) loadOlderMessages() (model, tea.Cmd) {
	if m.chat.loadingOlder || !m.chat.hasOlder || len(m.chat.messages) == 0 {
		return m, nil
	}
	m.chat.loadingOlder = true
	before := m.chat.messages[0].ID
	request := ShowRequest{Directory: m.directory, Conversation: m.chat.id, Before: &before}
	client := m.client
	return m, func() tea.Msg {
		view, err := client.Show(request)
		return showMsg{
			conversation: request.Conversation,
			mode:         showOlder,
			before:       before,
			view:         view,
			err:          err,
		}
	}
}

// onShow routes one transcript page response by its pagination mode and drains any queued refresh.
func (m model) onShow(msg showMsg) (tea.Model, tea.Cmd) {
	if msg.conversation != m.chat.id {
		return m, nil
	}
	if msg.mode == showOlder {
		next, cmd := m.onShowOlder(msg)
		return next.(model).loadMissingTaskNumbers(cmd)
	}
	m.chat.polling = false
	if msg.err != nil {
		return m.flushPendingShow(m.fail(msg.err), nil)
	}
	var next tea.Model
	var cmd tea.Cmd
	switch msg.mode {
	case showAfter:
		next, cmd = m.onShowAfter(msg)
	case showStatus:
		next, cmd = m.onShowStatus(msg)
	default:
		next, cmd = m.onShowWindow(msg)
	}
	next, cmd = next.(model).flushPendingShow(next.(model), cmd)
	return next.(model).loadMissingTaskNumbers(cmd)
}

// loadMissingTaskNumbers adds a task list request when the chat shows a task that has no
// number yet.
func (m model) loadMissingTaskNumbers(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if !m.missingTaskNumbers() {
		return m, cmd
	}
	m, load := m.loadTasks()
	return m, tea.Batch(cmd, load)
}

// flushPendingShow runs a queued tail jump or refresh once the in-flight Show finishes.
func (m model) flushPendingShow(next model, cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if next.chat.polling {
		return next, cmd
	}
	if next.chat.tailPending {
		next.chat.tailPending = false
		next.chat.refreshPending = false
		var tailCmd tea.Cmd
		next, tailCmd = next.loadTail()
		return next, tea.Batch(cmd, tailCmd)
	}
	if next.chat.refreshPending {
		next.chat.refreshPending = false
		var refreshCmd tea.Cmd
		next, refreshCmd = next.refreshChat()
		return next, tea.Batch(cmd, refreshCmd)
	}
	return next, cmd
}

// applyChatLifecycle expires cached files and drops prompts and codes invalidated by a close
// or retirement.
func (m *model) applyChatLifecycle(filesRemovedThrough int64) {
	m.chat.filesRemovedThrough = max(m.chat.filesRemovedThrough, filesRemovedThrough)
	m.expireChatFiles(time.Now())
	if !m.chat.loaded || len(m.chat.view.Status.Members) == 0 {
		return
	}
	if !m.chat.view.Status.Open {
		delete(m.openInvites, m.chat.id)
		delete(m.invitations, m.chat.id)
		m.inviteWindow.open = false
		m.chat.closing = false
		m.chat.deprecateOnClose = false
		m.chat.retiring = ""
		return
	}
	if m.chat.retiring != "" {
		if member, ok := m.chat.view.Status.Members[m.chat.retiring]; !ok || member.State == "retired" {
			m.chat.retiring = ""
		}
	}
}

// onShowStatus refreshes status metadata without replacing the loaded transcript window.
func (m model) onShowStatus(msg showMsg) (tea.Model, tea.Cmd) {
	selectedName := m.selectedMember()
	prevMembers := m.chat.view.Status.Members
	prevOpen := m.chat.view.Status.Open
	prevArchived := m.chat.view.Archived
	rolesChanged := memberRolesChanged(prevMembers, msg.view.Status.Members)
	listChanged := m.chat.loaded && (rosterChanged(prevMembers, msg.view.Status.Members) ||
		prevOpen != msg.view.Status.Open ||
		prevArchived != msg.view.Archived)
	m.chat.view.Title = msg.view.Title
	m.chat.view.Brief = msg.view.Brief
	m.chat.view.Created = msg.view.Created
	m.chat.view.Status = msg.view.Status
	m.chat.view.Archived = msg.view.Archived
	m.chat.view.TotalMessages = msg.view.TotalMessages
	if msg.view.Cursor <= m.chat.cursor {
		m.chat.hasNewer = false
	}
	if rolesChanged {
		m.chat.version++
	}
	m.applyChatLifecycle(msg.view.FilesRemovedThrough)
	m.restoreSelection(selectedName)
	m.syncOpenChatInList()
	m = m.succeed()
	if listChanged {
		return m, m.loadList()
	}
	return m, nil
}

// onShowWindow replaces the loaded window after an initial tail, start, or search-jump load.
func (m model) onShowWindow(msg showMsg) (tea.Model, tea.Cmd) {
	m.chat.messages = msg.view.Messages
	m.chat.cursor = msg.view.Cursor
	m.chat.view = msg.view
	m.chat.loaded = true
	m.chat.version++
	m.applyChatLifecycle(msg.view.FilesRemovedThrough)
	m.syncOpenChatInList()
	m = m.succeed()
	switch msg.mode {
	case showStart:
		m.chat.hasOlder = false
		m.chat.hasNewer = msg.view.More
	case showJump:
		m.chat.hasOlder = msg.view.More
		m.chat.hasNewer = jumpHasNewer(msg.view)
	default:
		m.chat.hasOlder = msg.view.More
		m.chat.hasNewer = false
		m.chat.scroll = 0
	}
	if m.chat.jumping {
		m = m.scrollToTarget()
	}
	m.clampChatScroll()
	if msg.mode == showTail && m.chat.hasOlder && !m.chat.loadingOlder {
		_, center, _ := m.columnWidths()
		if len(m.transcriptLines(center)) < m.transcriptHeight(center) {
			return m.loadOlderMessages()
		}
	}
	return m, nil
}

// jumpHasNewer reports whether messages after the jump page may exist.
func jumpHasNewer(view ConversationView) bool {
	if view.TotalMessages != nil && !view.More && len(view.Messages) >= *view.TotalMessages {
		return false
	}
	return len(view.Messages) > 0
}

// onShowOlder prepends an older page above the loaded messages without shifting the viewport.
func (m model) onShowOlder(msg showMsg) (tea.Model, tea.Cmd) {
	m.chat.loadingOlder = false
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	if len(m.chat.messages) == 0 || msg.before != m.chat.messages[0].ID {
		return m, nil
	}
	selectedName := m.selectedMember()
	rolesChanged := memberRolesChanged(m.chat.view.Status.Members, msg.view.Status.Members)
	m.chat.view.Status = msg.view.Status
	m.chat.view.TotalMessages = msg.view.TotalMessages
	m.chat.hasOlder = msg.view.More
	older := filterBefore(msg.view.Messages, m.chat.messages[0].ID)
	if len(older) > 0 {
		combined := make([]TranscriptMessage, 0, len(older)+len(m.chat.messages))
		combined = append(combined, older...)
		combined = append(combined, m.chat.messages...)
		m.chat.messages = combined
		m.chat.version++
	} else if rolesChanged {
		m.chat.version++
	}
	m.applyChatLifecycle(msg.view.FilesRemovedThrough)
	m.restoreSelection(selectedName)
	m.syncOpenChatInList()
	m.clampChatScroll()
	return m.succeed(), nil
}

// onShowAfter appends newer messages, preserving scroll only when genuinely scrolled up.
func (m model) onShowAfter(msg showMsg) (tea.Model, tea.Cmd) {
	if msg.after != m.chat.cursor {
		return m, nil
	}
	_, center, _ := m.columnWidths()
	maxBefore := m.maxTranscriptScroll()
	wasScrolledUp := m.chat.scroll > 0 && maxBefore > 0
	wasLoaded := m.chat.loaded
	selectedName := m.selectedMember()
	prevMembers := m.chat.view.Status.Members
	prevOpen := m.chat.view.Status.Open
	prevArchived := m.chat.view.Archived
	rolesChanged := memberRolesChanged(prevMembers, msg.view.Status.Members)
	listChanged := wasLoaded && (rosterChanged(prevMembers, msg.view.Status.Members) ||
		prevOpen != msg.view.Status.Open ||
		prevArchived != msg.view.Archived)
	added := msg.view.Messages
	if len(m.chat.messages) > 0 {
		added = filterAfter(added, m.chat.messages[len(m.chat.messages)-1].ID)
	}
	if len(added) > 0 {
		m.chat.messages = append(m.chat.messages, added...)
		m.chat.version++
	} else if rolesChanged {
		m.chat.version++
	}
	m.chat.cursor = msg.view.Cursor
	m.chat.view = msg.view
	m.chat.loaded = true
	m.applyChatLifecycle(msg.view.FilesRemovedThrough)
	m.restoreSelection(selectedName)
	m.syncOpenChatInList()
	if wasScrolledUp && len(added) > 0 {
		m.chat.scroll += len(messageLines(added, msg.view.Status.Members, m.chat.tasks.numbers, center, 0))
	}
	m.clampChatScroll()
	m = m.succeed()
	var commands []tea.Cmd
	if listChanged {
		commands = append(commands, m.loadList())
	}
	if m.chat.hasNewer {
		m.chat.hasNewer = msg.view.More
		return m, tea.Batch(commands...)
	}
	if msg.view.More && m.chat.scroll == 0 {
		var poll tea.Cmd
		m, poll = m.pollChat()
		commands = append(commands, poll)
	}
	return m, tea.Batch(commands...)
}

// filterBefore returns messages strictly older than limit.
func filterBefore(messages []TranscriptMessage, limit int64) []TranscriptMessage {
	var out []TranscriptMessage
	for _, message := range messages {
		if message.ID < limit {
			out = append(out, message)
		}
	}
	return out
}

// filterAfter returns messages strictly newer than limit.
func filterAfter(messages []TranscriptMessage, limit int64) []TranscriptMessage {
	var out []TranscriptMessage
	for _, message := range messages {
		if message.ID > limit {
			out = append(out, message)
		}
	}
	return out
}

// memberRolesChanged reports whether any participant role was added or changed.
func memberRolesChanged(before map[string]MemberStatus, after map[string]MemberStatus) bool {
	if len(before) != len(after) {
		return true
	}
	for name, member := range after {
		if prev, found := before[name]; !found || prev.Role != member.Role {
			return true
		}
	}
	return false
}

// rosterChanged reports whether membership, roles, joined state, or archived state changed.
func rosterChanged(before map[string]MemberStatus, after map[string]MemberStatus) bool {
	if memberRolesChanged(before, after) {
		return true
	}
	for name, member := range after {
		prev := before[name]
		if (prev.State == "retired") != (member.State == "retired") ||
			(prev.State == "invited") != (member.State == "invited") {
			return true
		}
	}
	return false
}

// restoreSelection keeps the team selection on the same member after roster updates.
func (m *model) restoreSelection(name string) {
	names := m.slotNames()
	if len(names) == 0 {
		m.chat.selected = 0
		return
	}
	if name != "" {
		if index := slices.Index(names, name); index >= 0 {
			m.chat.selected = index
			return
		}
	}
	m.chat.selected = min(max(m.chat.selected, 0), len(names)-1)
}

// scrollToTarget scrolls the transcript so the target message starts at the top of the
// view and marks it. A target that is not in the transcript, such as the brief, scrolls to
// the start.
func (m model) scrollToTarget() model {
	m.chat.jumping = false
	_, center, _ := m.columnWidths()
	for _, message := range m.chat.messages {
		if message.ID == m.chat.jumpTarget {
			m.chat.highlight = message.ID
			break
		}
	}
	lines := m.transcriptLines(center)
	total := len(lines)
	top := 0
	cursor := 0
	if m.chat.hasOlder {
		cursor = 1
	}
	cache := m.chat.linesCache
	for _, message := range m.chat.messages {
		if message.ID == m.chat.jumpTarget {
			top = cursor
			break
		}
		if cache != nil {
			if cached, ok := cache.perMessage[message.ID]; ok {
				cursor += len(cached.lines)
				continue
			}
		}
		cursor += len(singleMessageLines(message, m.chat.view.Status.Members, m.chat.tasks.numbers, center, m.chat.highlight))
	}
	height := m.transcriptHeight(center)
	m.chat.scroll = max(min(total-top-height, total-height), 0)
	return m
}

// transcriptHeight returns the rows the transcript gets between the header and the
// message line.
func (m model) transcriptHeight(width int) int {
	bodyHeight := max(m.height-2, 1)
	return max(bodyHeight-m.chatHeaderHeight(width)-composerLines, 1)
}

// chatKey handles a key in the conversation view. Keys that work everywhere come first,
// then the keys of the focused part.
func (m model) chatKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.chat.closing {
		return m.closingKey(msg)
	}
	if m.chat.retiring != "" {
		return m.retiringKey(msg)
	}
	if next, handled := m.mentionKey(msg); handled {
		return next, nil
	}
	switch msg.String() {
	case "tab":
		return m.cycleChatFocus(1)
	case "shift+tab":
		return m.cycleChatFocus(-1)
	case "ctrl+x":
		return m.startClosing()
	case "ctrl+p":
		return m.openInvite(""), nil
	case "ctrl+l":
		return m.prefillLaunch()
	case "ctrl+r":
		return m.reissueSelected()
	case "ctrl+t":
		if m.chat.tab == tabTasks {
			return m.setChatTab(tabChat)
		}
		return m.setChatTab(tabTasks)
	case "ctrl+g":
		return m.openConcepts()
	case openFilesKey:
		return m.openFilesMenu()
	case "pgup", "pgdown":
		if m.chat.tab == tabTasks && m.chat.focus == focusInput {
			return m.tasksKey(msg)
		}
		return m.scrollTranscript(msg.String())
	}
	switch m.chat.focus {
	case focusTeam:
		return m.teamKey(msg)
	case focusList:
		return m.chatListKey(msg)
	}
	if m.chat.tab == tabTasks {
		return m.tasksKey(msg)
	}
	return m.inputKey(msg)
}

// setChatFocus moves keys to the input, the team panel or the chat list, in that cycle.
func (m model) setChatFocus(focus chatFocus) (tea.Model, tea.Cmd) {
	m.chat.focus = focus % 3
	if m.chat.focus == focusInput && m.chat.tab == tabChat {
		return m, m.chat.input.Focus()
	}
	m.chat.input.Blur()
	return m, nil
}

// cycleChatFocus moves focus step parts along the input, team, list cycle and skips a
// panel that the terminal is too narrow to show, so keys never go to a hidden part.
func (m model) cycleChatFocus(step int) (tea.Model, tea.Cmd) {
	focus := m.chat.focus
	for range 3 {
		focus = (focus + chatFocus(step) + 3) % 3
		if m.chatFocusShown(focus) {
			break
		}
	}
	return m.setChatFocus(focus)
}

// chatFocusShown reports whether the part of the conversation screen is on screen. The
// message line always is; the chat list and team panel drop out on narrow terminals.
func (m model) chatFocusShown(focus chatFocus) bool {
	list, _, team := m.columnWidths()
	switch focus {
	case focusList:
		return list > 0
	case focusTeam:
		return team > 0
	}
	return true
}

// inputKey handles a key while the message line has focus.
func (m model) inputKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		return m.submitInput()
	case "esc":
		if !m.chatFocusShown(focusList) {
			return m, nil
		}
		return m.setChatFocus(focusList)
	case "up", "down":
		return m.scrollTranscript(msg.String())
	}
	before, position := m.chat.input.Value(), m.chat.input.Position()
	var command tea.Cmd
	m.chat, command = m.chat.updateInput(msg)
	if m.chat.input.Value() != before || m.chat.input.Position() != position {
		m.chat.mention = mentionState{}
	}
	return m, command
}

// teamKey handles a key while the team panel has focus.
func (m model) teamKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.chat.selected = max(m.chat.selected-1, 0)
		return m.revealSelectedMember(max(m.height-2, 1)), nil
	case "down", "j":
		m.chat.selected = min(m.chat.selected+1, max(len(m.slotNames())-1, 0))
		return m.revealSelectedMember(max(m.height-2, 1)), nil
	case "c":
		return m.copyMemberPrompt()
	case "r":
		return m.reissueSelected()
	case "p":
		return m.pingSelected()
	case "l":
		return m.prefillLaunch()
	case "m":
		return m.makeLeadSelected()
	case "e":
		return m.renameMemberSelected()
	case "g":
		return m.startSelectedGoal()
	case "G":
		return m.startGoal("")
	case "d":
		return m.retireSelected()
	case "a":
		return m.toggleArchived(), nil
	case "i":
		m.chat.input.SetValue("/invite ")
		m.chat.input.CursorEnd()
		next, command := m.setChatFocus(focusInput)
		return next.(model).inform("Type the new member's name and press enter."), command
	case "x":
		return m.startClosing()
	case "esc":
		return m.setChatFocus(focusInput)
	}
	return m, nil
}

// chatListKey handles a key while the chat list has focus inside a conversation.
func (m model) chatListKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "n":
		return m.openForm()
	case "c":
		return m.openCores()
	case "/", "a", "v", "e", "f":
		return m.listAction(msg.String())
	case "w":
		return m.openWorkplaces()
	case "s":
		return m.openStation()
	case "esc":
		return m.setChatFocus(focusInput)
	case "q":
		return m, tea.Quit
	}
	return m.listNavigate(msg.String())
}

// copyMemberPrompt copies the selected member's join prompt, or asks for a new code when this
// session has none for that member.
func (m model) copyMemberPrompt() (tea.Model, tea.Cmd) {
	name := m.selectedMember()
	if name == "" {
		return m, nil
	}
	member := m.chat.view.Status.Members[name]
	if member.State != "invited" || member.LaunchState != "" {
		return m.showError(cleanLine(name) + " has no join prompt to copy."), nil
	}
	if _, found := m.knownInvitation(name); !found {
		return m.inform("Getting a new code for " + cleanLine(name) + "."), m.invite(name)
	}
	return m.copyPrompt(name)
}

// scrollTranscript moves the transcript for a scroll key and triggers auto-pagination near edges.
func (m model) scrollTranscript(key string) (model, tea.Cmd) {
	switch key {
	case "up":
		return m.scrollTranscriptBy(1)
	case "down":
		return m.scrollTranscriptBy(-1)
	case "pgup":
		return m.scrollTranscriptBy(scrollPageSize)
	case "pgdown":
		return m.scrollTranscriptBy(-scrollPageSize)
	}
	return m, nil
}

// scrollTranscriptBy shifts the transcript offset by delta lines (positive scrolls up),
// clamps it to the real scroll bounds, and auto-loads older or newer pages near the edges.
func (m model) scrollTranscriptBy(delta int) (model, tea.Cmd) {
	maxScroll := m.maxTranscriptScroll()
	m.chat.scroll = min(max(m.chat.scroll+delta, 0), maxScroll)
	if delta > 0 && m.chat.loaded && m.chat.hasOlder && !m.chat.loadingOlder &&
		maxScroll-m.chat.scroll <= autoPageThreshold {
		return m.loadOlderMessages()
	}
	if delta < 0 && m.chat.loaded && m.chat.hasNewer && !m.chat.polling &&
		m.chat.scroll <= autoPageThreshold {
		return m.pollChat()
	}
	return m, nil
}

// maxTranscriptScroll returns the largest valid scroll offset for the current viewport.
func (m model) maxTranscriptScroll() int {
	if m.chat.id == "" {
		return 0
	}
	_, center, _ := m.columnWidths()
	return max(len(m.transcriptLines(center))-m.transcriptHeight(center), 0)
}

// clampChatScroll keeps m.chat.scroll within [0, maxTranscriptScroll] so resizing or
// short chats never leave a stale non-zero offset that hides new messages.
func (m *model) clampChatScroll() {
	if m.chat.id == "" {
		return
	}
	m.chat.scroll = min(max(m.chat.scroll, 0), m.maxTranscriptScroll())
}
