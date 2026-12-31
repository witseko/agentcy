package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/witseko/agentcy/internal/wire"
)

// startClosing starts the close of the open chat. Unfinished tasks open the alert first.
func (m model) startClosing() (tea.Model, tea.Cmd) {
	if count := m.openTaskCount(); count > 0 {
		m.taskAlert = taskAlertState{open: true, conversation: m.chat.id, count: count}
		return m, nil
	}
	return m.askCloseSummary()
}

// askCloseSummary asks for an optional summary before the conversation closes.
func (m model) askCloseSummary() (tea.Model, tea.Cmd) {
	m.chat.closing = true
	m.resizeInputs()
	m.chat.input.Blur()
	return m, m.chat.summary.Focus()
}

// closingKey handles a key while the close confirmation shows.
func (m model) closingKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.chat.closing = false
		m.chat.deprecateOnClose = false
		m.chat.summary.Blur()
		m.chat.focus = focusInput
		return m, m.chat.input.Focus()
	case "enter":
		request := CloseRequest{
			Directory: m.directory, Conversation: m.chat.id,
			Summary:        strings.TrimSpace(m.chat.summary.Value()),
			DeprecateTasks: m.chat.deprecateOnClose,
		}
		m.chat.closing = false
		m.chat.deprecateOnClose = false
		m.chat.summary.Reset()
		m.chat.summary.Blur()
		m.chat.focus = focusInput
		client := m.client
		return m.inform("Closing."), tea.Batch(m.chat.input.Focus(), func() tea.Msg {
			_, err := client.Close(request)
			return closedMsg{err: err}
		})
	}
	var command tea.Cmd
	m.chat, command = m.chat.updateInput(msg)
	return m, command
}

// onClosed reports the result of a close request and reads the summary message.
func (m model) onClosed(msg closedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	delete(m.openInvites, m.chat.id)
	m = m.showSuccess("Chat closed.")
	m, poll := m.refreshChat()
	return m, tea.Batch(poll, m.loadList())
}

// reopenChat sends an operator_reopen request for a closed conversation.
func (m model) reopenChat(conversation string, note string) (tea.Model, tea.Cmd) {
	request := ReopenRequest{
		Directory:    m.directory,
		Conversation: conversation,
		Note:         strings.TrimSpace(note),
	}
	client := m.client
	return m.inform("Reopening."), func() tea.Msg {
		_, err := client.Reopen(request)
		return reopenedMsg{conversation: conversation, err: err}
	}
}

// onReopened reports the result of a reopen request and refreshes the chat and list.
func (m model) onReopened(msg reopenedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	m = m.showSuccess("Chat reopened.")
	if m.screen == screenChat && m.chat.id == msg.conversation {
		m, poll := m.refreshChat()
		return m, tea.Batch(poll, m.loadList())
	}
	return m, m.loadList()
}

// pauseChat sends an operator_pause or operator_resume request for an open conversation.
func (m model) pauseChat(conversation string, note string, pause bool) (tea.Model, tea.Cmd) {
	request := PauseRequest{Directory: m.directory, Conversation: conversation, Note: strings.TrimSpace(note)}
	client := m.client
	if pause {
		return m.inform("Pausing."), func() tea.Msg {
			_, err := client.Pause(request)
			return pauseChangedMsg{conversation: conversation, paused: true, err: err}
		}
	}
	return m.inform("Resuming."), func() tea.Msg {
		result, err := client.Resume(request)
		return pauseChangedMsg{conversation: conversation, relaunched: result.Relaunched, err: err}
	}
}

// onPauseChanged reports the result of a pause or resume and refreshes the chat and list.
func (m model) onPauseChanged(msg pauseChangedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	switch {
	case msg.paused:
		m = m.showSuccess("Chat paused. Its chats stop and its fresh runs end.")
	case len(msg.relaunched) > 0:
		names := make([]string, len(msg.relaunched))
		for index, name := range msg.relaunched {
			names[index] = cleanLine(name)
		}
		m = m.showSuccess("Chat resumed. Relaunched " + strings.Join(names, ", ") + ".")
	default:
		m = m.showSuccess("Chat resumed.")
	}
	if m.screen == screenChat && m.chat.id == msg.conversation {
		m, poll := m.refreshChat()
		return m, tea.Batch(poll, m.loadList())
	}
	return m, m.loadList()
}

// retireSelected asks for confirmation before retiring the selected member.
func (m model) retireSelected() (tea.Model, tea.Cmd) {
	name := m.selectedMember()
	if name == "" {
		return m.inform("Select a member in the team panel first."), nil
	}
	return m.startRetiring(name)
}

// startRetiring confirms retiring one active member from an open chat.
func (m model) startRetiring(name string) (tea.Model, tea.Cmd) {
	if m.chat.loaded && !m.chat.view.Status.Open {
		return m.showError("This chat is closed."), nil
	}
	member, found := m.chat.view.Status.Members[name]
	if found && member.State == "retired" {
		return m.showError(cleanLine(name) + " is already archived."), nil
	}
	m.chat.retiring = name
	m.chat.input.Blur()
	return m, nil
}

// retiringKey handles a key while the retire confirmation shows.
func (m model) retiringKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.chat.retiring = ""
		return m, nil
	case "enter":
		name := m.chat.retiring
		m.chat.retiring = ""
		return m.inform("Retiring " + cleanLine(name) + "."), m.retire(name)
	}
	return m, nil
}

// retire sends an operator_retire request for one participant.
func (m model) retire(name string) tea.Cmd {
	request := RetireRequest{Directory: m.directory, Conversation: m.chat.id, Name: name}
	client := m.client
	return func() tea.Msg {
		result, err := client.Retire(request)
		return retiredMsg{participant: result.Participant, err: err}
	}
}

// onRetired drops any cached invitation for the retired slot and refreshes the chat.
func (m model) onRetired(msg retiredMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	delete(m.invitations[m.chat.id], foldName(msg.participant))
	m = m.showSuccess("Retired " + cleanLine(msg.participant) + ".")
	m, poll := m.refreshChat()
	return m, tea.Batch(poll, m.loadList())
}

// selectedOpenMember checks that the chat is open and a member is selected in the team
// panel. On failure it returns the updated model with an error or notice and ok=false.
func (m model) selectedOpenMember() (string, MemberStatus, model, bool) {
	if m.chat.loaded && !m.chat.view.Status.Open {
		return "", MemberStatus{}, m.showError("This chat is closed."), false
	}
	name := m.selectedMember()
	if name == "" {
		return "", MemberStatus{}, m.inform("Select a member in the team panel first."), false
	}
	return name, m.chat.view.Status.Members[name], m, true
}

// renameMemberSelected opens the rename dialog for the selected active member.
func (m model) renameMemberSelected() (tea.Model, tea.Cmd) {
	name, member, next, ok := m.selectedOpenMember()
	if !ok {
		return next, nil
	}
	if member.Role == "human" {
		return m.showError("You cannot rename yourself."), nil
	}
	if member.State == "retired" {
		return m.showError(cleanLine(name) + " is retired."), nil
	}
	return m.startRenameMember(name)
}

// makeLeadSelected promotes the selected active member to lead.
func (m model) makeLeadSelected() (tea.Model, tea.Cmd) {
	name, member, next, ok := m.selectedOpenMember()
	if !ok {
		return next, nil
	}
	if member.State == "retired" {
		return m.showError(cleanLine(name) + " is archived and cannot be made lead."), nil
	}
	if member.Role == "lead" {
		return m.showError(cleanLine(name) + " is already the lead."), nil
	}
	return m.inform("Making " + cleanLine(name) + " lead."), m.setRole(name, "lead")
}

// setRole sends an operator_set_role request for one participant.
func (m model) setRole(name string, role string) tea.Cmd {
	request := SetRoleRequest{
		Directory: m.directory, Conversation: m.chat.id, Name: name, Role: role,
	}
	client := m.client
	return func() tea.Msg {
		result, err := client.SetRole(request)
		return roleChangedMsg{result: result, err: err}
	}
}

// onRoleChanged reports the updated role and immediately refreshes the chat and sidebar.
func (m model) onRoleChanged(msg roleChangedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	m = m.showSuccess(fmt.Sprintf("%s is now %s.", cleanLine(msg.result.Participant), cleanLine(msg.result.Role)))
	m, poll := m.refreshChat()
	return m, tea.Batch(poll, m.loadList())
}

// submitInput runs a slash command or posts the input line as the human.
func (m model) submitInput() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.chat.input.Value())
	if text == "" {
		return m, nil
	}
	if strings.HasPrefix(text, "/") {
		return m.runCommand(text)
	}
	post, err := parsePost(text, m.chat.view.Status.Members)
	if err != nil {
		return m.showError(err.Error()), nil
	}
	m.chat.input.Reset()
	request := PostRequest{
		Directory: m.directory, Conversation: m.chat.id, SubmissionID: submissionID(),
		Body: post.body, Kind: post.kind, To: post.to,
	}
	client := m.client
	return m, func() tea.Msg {
		_, err := client.Post(request)
		return postedMsg{err: err}
	}
}

// onPosted shows a failed post and otherwise jumps to the tail and reads the new message at once.
func (m model) onPosted(msg postedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	m.chat.scroll = 0
	if m.chat.hasNewer {
		return m.loadTailRefresh()
	}
	return m.refreshChat()
}

// parsePost reads an optional leading ? (a question) and an optional @Name addressee that
// must name a member other than the human. Both orders work: "?@Lead text" and "@Lead ?text".
func parsePost(text string, members map[string]MemberStatus) (humanPost, error) {
	post := humanPost{kind: "note"}
	text = post.takeQuestion(text)
	if strings.HasPrefix(text, "@") {
		name, rest, err := addressee(text[1:], members)
		if err != nil {
			return humanPost{}, err
		}
		post.to = name
		text = post.takeQuestion(rest)
	}
	post.body = strings.TrimSpace(text)
	if post.body == "" {
		return humanPost{}, errors.New("type a message after the name or ?")
	}
	return post, nil
}

// takeQuestion removes a leading ? and marks the post as a question.
func (p *humanPost) takeQuestion(text string) string {
	text = strings.TrimSpace(text)
	if rest, found := strings.CutPrefix(text, "?"); found {
		p.kind = "question"
		return rest
	}
	return text
}

// addressee matches the longest member name at the start of text, so names with spaces work.
func addressee(text string, members map[string]MemberStatus) (string, string, error) {
	best := ""
	for name, member := range members {
		if member.Role == "human" || len(name) > len(text) || len(name) <= len(best) {
			continue
		}
		if !strings.EqualFold(text[:len(name)], name) {
			continue
		}
		if len(text) == len(name) || text[len(name)] == ' ' {
			best = name
		}
	}
	if best == "" {
		word, _, _ := strings.Cut(text, " ")
		return "", "", fmt.Errorf("no member named @%s in this conversation", cleanLine(word))
	}
	return best, text[len(best):], nil
}

// runCommand handles /invite, /reinvite, /launch, /relaunch, /ping, /retire, /lead, /role, and /open-invite.
func (m model) runCommand(text string) (tea.Model, tea.Cmd) {
	command, argument, _ := strings.Cut(text, " ")
	argument = strings.TrimSpace(argument)
	switch {
	case command == "/invite" && argument != "":
		m.chat.input.Reset()
		return m, m.invite(argument)
	case command == "/reinvite" && argument != "":
		m.chat.input.Reset()
		return m.inform(m.reinviteNotice(argument)), m.reinvite(argument)
	case command == "/launch" && argument != "":
		cut := strings.LastIndex(argument, " ")
		if cut < 0 {
			return m.showError("Usage: /launch Name plugin"), nil
		}
		m.chat.input.Reset()
		return m, m.launch(strings.TrimSpace(argument[:cut]), argument[cut+1:])
	case command == "/relaunch" && argument != "":
		return m.runRelaunchCommand(argument)
	case command == "/ping" && argument != "":
		m.chat.input.Reset()
		return m.inform("Pinging " + cleanLine(argument) + "."), m.pingMember(argument)
	case command == "/retire" && argument != "":
		m.chat.input.Reset()
		return m.inform("Retiring " + cleanLine(argument) + "."), m.retire(argument)
	case command == "/lead" && argument != "":
		m.chat.input.Reset()
		return m.inform("Making " + cleanLine(argument) + " lead."), m.setRole(argument, "lead")
	case command == "/role" && argument != "":
		cut := strings.LastIndex(argument, " ")
		if cut < 0 {
			return m.showError("Usage: /role Name lead|co-lead|worker"), nil
		}
		name := strings.TrimSpace(argument[:cut])
		role := strings.ToLower(strings.TrimSpace(argument[cut+1:]))
		if name == "" || (role != "lead" && role != "co-lead" && role != "worker") {
			return m.showError("Usage: /role Name lead|co-lead|worker"), nil
		}
		m.chat.input.Reset()
		return m.inform(fmt.Sprintf("Setting %s as %s.", cleanLine(name), role)), m.setRole(name, role)
	case command == "/open-invite" && (argument == "" || strings.EqualFold(argument, "on")):
		m.chat.input.Reset()
		return m.inform("Enabling open invite."), m.setOpenInvite(true)
	case command == "/open-invite" && strings.EqualFold(argument, "off"):
		m.chat.input.Reset()
		return m.inform("Disabling open invite."), m.setOpenInvite(false)
	case command == "/budget" && argument != "":
		return m.runBudgetCommand(argument)
	case command == "/reopen":
		m.chat.input.Reset()
		return m.reopenChat(m.chat.id, argument)
	case command == "/pause" || command == "/resume":
		m.chat.input.Reset()
		return m.pauseChat(m.chat.id, argument, command == "/pause")
	}
	return m.inform("Commands: /invite Name, /reinvite Name, /launch Name plugin, /relaunch Name [plugin], /ping Name, /retire Name, /lead Name, /role Name role, /budget Name tokens [model], /open-invite [off], /pause [note], /resume [note], /reopen [note]"), nil
}

// runRelaunchCommand parses "/relaunch Name [plugin]" and dispatches a relaunch.
func (m model) runRelaunchCommand(argument string) (tea.Model, tea.Cmd) {
	if matched, found := m.matchMemberName(argument); found && len(m.plugins) == 1 {
		m.chat.input.Reset()
		return m.inform("Relaunching " + cleanLine(matched) + "."), m.relaunch(matched, m.plugins[0])
	}
	cut := strings.LastIndex(argument, " ")
	if cut < 0 {
		return m.showError("Usage: /relaunch Name plugin"), nil
	}
	name := strings.TrimSpace(argument[:cut])
	plugin := strings.TrimSpace(argument[cut+1:])
	if name == "" || plugin == "" {
		return m.showError("Usage: /relaunch Name plugin"), nil
	}
	m.chat.input.Reset()
	return m.inform("Relaunching " + cleanLine(name) + "."), m.relaunch(name, plugin)
}

// matchMemberName finds a non-human member of the open chat matching candidate case-insensitively.
func (m model) matchMemberName(candidate string) (string, bool) {
	for name, member := range m.chat.view.Status.Members {
		if member.Role != "human" && strings.EqualFold(name, candidate) {
			return name, true
		}
	}
	return "", false
}

// parseTokenAmount parses a positive integer token budget, supporting optional k/m suffixes.
func parseTokenAmount(raw string) (int64, error) {
	text := strings.ToLower(strings.TrimSpace(raw))
	multiplier := int64(1)
	if strings.HasSuffix(text, "k") {
		multiplier = 1000
		text = strings.TrimSuffix(text, "k")
	} else if strings.HasSuffix(text, "m") {
		multiplier = 1000000
		text = strings.TrimSuffix(text, "m")
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value <= 0 {
		return 0, errors.New("token budget must be a positive integer (e.g. 200000 or 200k)")
	}
	total := value * multiplier
	if total <= 0 || total > 1000000000 {
		return 0, errors.New("token budget must be between 1 and 1000000000")
	}
	return total, nil
}

// runBudgetCommand parses "/budget Name <tokens> [model]" and updates the participant's budget.
func (m model) runBudgetCommand(argument string) (tea.Model, tea.Cmd) {
	parts := strings.Fields(argument)
	if len(parts) < 2 {
		return m.inform("Usage: /budget Name tokens [model]"), nil
	}
	budgetIndex := len(parts) - 1
	modelName := ""
	tokens, err := parseTokenAmount(parts[budgetIndex])
	if err != nil && len(parts) >= 3 {
		budgetIndex = len(parts) - 2
		modelName = parts[len(parts)-1]
		tokens, err = parseTokenAmount(parts[budgetIndex])
	}
	if err != nil {
		return m.inform("Usage: /budget Name tokens [model]"), nil
	}
	name := strings.Join(parts[:budgetIndex], " ")
	if name == "" {
		return m.inform("Usage: /budget Name tokens [model]"), nil
	}
	m.chat.input.Reset()
	return m.inform(fmt.Sprintf("Updating budget for %s.", cleanLine(name))), m.setMemberBudget(name, tokens, modelName)
}

// setMemberBudget sends an operator_set_member_budget request for one participant.
func (m model) setMemberBudget(name string, budget int64, modelName string) tea.Cmd {
	request := SetMemberBudgetRequest{
		Directory:    m.directory,
		Conversation: m.chat.id,
		Name:         name,
		Model:        modelName,
		TokenBudget:  &budget,
	}
	client := m.client
	return func() tea.Msg {
		result, err := client.SetMemberBudget(request)
		return budgetUpdatedMsg{result: result, err: err}
	}
}

// onBudgetUpdated reports the updated budget and refreshes the conversation.
func (m model) onBudgetUpdated(msg budgetUpdatedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	detail := cleanLine(msg.result.Participant)
	if msg.result.TokenBudget != nil {
		detail += " budget " + formatTokens(*msg.result.TokenBudget)
	}
	if msg.result.Model != "" {
		detail += " (" + cleanLine(msg.result.Model) + ")"
	}
	m = m.showSuccess("Updated " + detail + ".")
	return m.refreshChat()
}

// setOpenInvite enables, rotates, or disables the shared room-level invite code.
func (m model) setOpenInvite(enabled bool) tea.Cmd {
	request := OpenInviteRequest{
		Directory: m.directory, Conversation: m.chat.id, Enabled: enabled,
	}
	client := m.client
	return func() tea.Msg {
		status, err := client.OpenInvite(request)
		return openInviteMsg{conversation: request.Conversation, status: status, err: err}
	}
}

// onOpenInvite updates the cached shared invite prompt and refreshes the conversation.
func (m model) onOpenInvite(msg openInviteMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	if !msg.status.OpenInvite {
		delete(m.openInvites, msg.conversation)
		if msg.conversation == m.chat.id {
			delete(m.inviteWindow.copied, openInviteCard)
			m.chat.view.Status.OpenInvite = false
			m = m.showSuccess("Open invite disabled.")
		}
		return m.refreshChat()
	}
	m.openInvites[msg.conversation] = OpenInviteInvitation{
		Code:       msg.status.Code,
		JoinPrompt: msg.status.JoinPrompt,
	}
	if msg.conversation != m.chat.id {
		return m, nil
	}
	m.chat.view.Status.OpenInvite = true
	delete(m.inviteWindow.copied, openInviteCard)
	m = m.openInvite(openInviteCard)
	m = m.inform("Open invite ready. Anyone can join with this prompt while the chat is open.")
	return m.refreshChat()
}

// invite adds or reissues a slot and then shows its join prompt.
func (m model) invite(name string) tea.Cmd {
	return m.sendInvite(InviteRequest{Directory: m.directory, Conversation: m.chat.id, Name: name}, "")
}

// reinvite gives a joined or retired member a new code and then shows its join prompt.
func (m model) reinvite(name string) tea.Cmd {
	return m.sendInvite(InviteRequest{
		Directory: m.directory, Conversation: m.chat.id, Name: name, Reinvite: true,
	}, "")
}

// reinviteNotice tells the human what the member's new chat will start from: its checkpoint,
// or the full history when the member has not posted one.
func (m model) reinviteNotice(name string) string {
	text := "Reinviting " + cleanLine(name) + "."
	member, found := m.chat.view.Status.Members[name]
	if !found {
		return text
	}
	if member.Checkpoint != nil {
		return fmt.Sprintf("%s The new chat continues from checkpoint #%d.", text, *member.Checkpoint)
	}
	return text + " It has no checkpoint, so the new chat will read the full history. Ask the member for one first."
}

// sendInvite runs one invitation request and reports its result as an invitedMsg. copyFor
// names the invite card that copies the prompt when it arrives, or is empty.
func (m model) sendInvite(request InviteRequest, copyFor string) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		invitation, err := client.Invite(request)
		return invitedMsg{conversation: request.Conversation, invitation: invitation, copyFor: copyFor, err: err}
	}
}

// launch fills a slot from a plugin.
func (m model) launch(name string, plugin string) tea.Cmd {
	return m.sendLaunch(name, plugin, false)
}

// relaunch starts a new fresh run for an existing slot from a plugin.
func (m model) relaunch(name string, plugin string) tea.Cmd {
	return m.sendLaunch(name, plugin, true)
}

// sendLaunch sends an operator_launch request and reports its result as a launchedMsg.
func (m model) sendLaunch(name, plugin string, relaunch bool) tea.Cmd {
	request := LaunchRequest{
		Directory: m.directory, Conversation: m.chat.id, Name: name, Plugin: plugin, Relaunch: relaunch,
	}
	client := m.client
	return func() tea.Msg {
		queued, err := client.Launch(request)
		return launchedMsg{name: name, relaunch: relaunch, queued: queued, err: err}
	}
}

// onLaunched reports the launch state, drops the slot's old join code, and refreshes the chat.
func (m model) onLaunched(msg launchedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	delete(m.invitations[m.chat.id], foldName(msg.name))
	noun := "Launch"
	if msg.relaunch {
		noun = "Relaunch"
	}
	m = m.inform(fmt.Sprintf("%s for %s is %s.", noun, cleanLine(msg.name), cleanLine(msg.queued.State)))
	m, poll := m.refreshChat()
	return m, tea.Batch(poll, m.loadList())
}

// pingSelected sends an out-of-band ping to the member selected in the team panel.
func (m model) pingSelected() (tea.Model, tea.Cmd) {
	if m.chat.loaded && !m.chat.view.Status.Open {
		return m.showError("This chat is closed."), nil
	}
	name := m.selectedMember()
	if name == "" {
		return m.inform("Select a member in the team panel first."), nil
	}
	if m.chat.view.Status.Members[name].State == "retired" {
		return m.showError(cleanLine(name) + " is archived."), nil
	}
	return m.inform("Pinging " + cleanLine(name) + "."), m.pingMember(name)
}

// pingMember sends an operator_ping request for name.
func (m model) pingMember(name string) tea.Cmd {
	request := PingRequest{Directory: m.directory, Conversation: m.chat.id, Name: name}
	client := m.client
	return func() tea.Msg {
		result, err := client.Ping(request)
		return pingedMsg{name: name, result: result, err: err}
	}
}

// onPinged displays the ping outcome and refreshes the conversation status.
func (m model) onPinged(msg pingedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		return m.fail(msg.err), nil
	}
	m = m.showPingNotice(msg.result)
	return m.refreshChat()
}

// showPingNotice formats one out-of-band ping result as a success or warning notice.
func (m model) showPingNotice(result PingResult) model {
	name := cleanLine(result.Participant)
	rtt := ""
	if result.PingRTTMs != nil {
		rtt = fmt.Sprintf(" (%dms)", *result.PingRTTMs)
	}
	switch result.Status {
	case wire.PingStatusWoken:
		return m.showSuccess(fmt.Sprintf("Woke %s from waiting read%s.", name, rtt))
	case wire.PingStatusConnected:
		return m.showSuccess(fmt.Sprintf("%s is connected%s, busy or between reads.", name, rtt))
	case wire.PingStatusUnresponsive:
		return m.showError(fmt.Sprintf("%s shim is open, but its MCP host did not respond to ping.", name))
	case wire.PingStatusNotJoined:
		return m.inform(fmt.Sprintf("%s has not joined yet.", name))
	default:
		detail := ""
		if result.IdleSeconds != nil {
			detail = " (last active " + idle(*result.IdleSeconds) + " ago)"
		}
		return m.inform(fmt.Sprintf("%s has no active bridge connection%s.", name, detail))
	}
}

// needsRelaunch reports whether member has a confirmed ended fresh run that can be
// relaunched from a plugin.
func needsRelaunch(member MemberStatus) bool {
	return isLaunchEnded(member.LaunchState) && member.LaunchState != "unknown"
}

// canLaunchFromPlugin reports whether member can be launched or relaunched from a plugin
// without cutting off a live manual chat or an active/unknown fresh run.
func canLaunchFromPlugin(member MemberStatus) bool {
	return (member.State == "invited" && member.LaunchState == "") || needsRelaunch(member)
}

// prefillLaunch puts a launch or relaunch command for the selected member into the message line.
func (m model) prefillLaunch() (tea.Model, tea.Cmd) {
	name := m.selectedMember()
	if name == "" {
		return m.inform("Select a member in the team panel first."), nil
	}
	return m.prefillLaunchFor(name)
}

// reissueSelected asks for a new join code for the selected member. A member who joined or
// retired is reinvited instead.
func (m model) reissueSelected() (tea.Model, tea.Cmd) {
	name := m.selectedMember()
	if name == "" {
		return m.inform("Select a member in the team panel first."), nil
	}
	if m.chat.view.Status.Members[name].State != "invited" {
		return m.inform(m.reinviteNotice(name)), m.reinvite(name)
	}
	return m.inform("Getting a new code for " + cleanLine(name) + "."), m.invite(name)
}

// onInvited keeps the new code in memory, shows or copies its join prompt, and refreshes the
// chat.
func (m model) onInvited(msg invitedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if msg.copyFor != "" && msg.conversation == m.chat.id {
			delete(m.inviteWindow.copied, inviteCopyKey(msg.copyFor))
		}
		return m.fail(msg.err), nil
	}
	if m.invitations[msg.conversation] == nil {
		m.invitations[msg.conversation] = map[string]JoinInvitation{}
	}
	m.invitations[msg.conversation][foldName(msg.invitation.Participant)] = msg.invitation
	if msg.conversation != m.chat.id {
		return m, nil
	}
	if m.chat.view.Status.Members == nil {
		m.chat.view.Status.Members = map[string]MemberStatus{}
	}
	if _, exists := m.chat.view.Status.Members[msg.invitation.Participant]; !exists {
		m.chat.view.Status.Members[msg.invitation.Participant] = MemberStatus{
			Role:  msg.invitation.Role,
			State: "invited",
		}
	}
	if msg.copyFor != "" {
		next, copyPrompt := m.copyPrompt(msg.invitation.Participant)
		m, poll := next.refreshChat()
		return m, tea.Batch(copyPrompt, poll, m.loadList())
	}
	m = m.openInvite(msg.invitation.Participant)
	delete(m.inviteWindow.copied, foldName(msg.invitation.Participant))
	m = m.inform("New code for " + cleanLine(msg.invitation.Participant) + ". It works once and expires in one hour.")
	m, poll := m.refreshChat()
	return m, tea.Batch(poll, m.loadList())
}

// slotNames returns the member names other than the human in team order.
func (m model) slotNames() []string {
	var names []string
	for _, name := range m.visibleMembers() {
		if m.chat.view.Status.Members[name].Role != "human" {
			names = append(names, name)
		}
	}
	return names
}

// visibleMembers returns the members the team panel draws, in team order. Archived members
// are left out while the ARCHIVED section is collapsed.
func (m model) visibleMembers() []string {
	active, archived := partitionMembers(m.chat.view.Status.Members)
	if m.archivedCollapsed {
		return active
	}
	return append(active, archived...)
}

// toggleArchived collapses or expands the ARCHIVED section and keeps the selected member.
func (m model) toggleArchived() model {
	selected := m.selectedMember()
	m.archivedCollapsed = !m.archivedCollapsed
	m.restoreSelection(selected)
	return m
}

// selectedMember returns the member selected in the team panel, or "" when there is none.
func (m model) selectedMember() string {
	names := m.slotNames()
	if len(names) == 0 {
		return ""
	}
	return names[min(max(m.chat.selected, 0), len(names)-1)]
}

// partitionMembers splits members into active and archived slices, each ordered by role then name.
func partitionMembers(members map[string]MemberStatus) ([]string, []string) {
	var active, archived []string
	for name, member := range members {
		if member.State == "retired" {
			archived = append(archived, name)
		} else {
			active = append(active, name)
		}
	}
	order := func(left, right string) int {
		if cmp := roleOrder[members[left].Role] - roleOrder[members[right].Role]; cmp != 0 {
			return cmp
		}
		return strings.Compare(foldName(left), foldName(right))
	}
	slices.SortFunc(active, order)
	slices.SortFunc(archived, order)
	return active, archived
}
