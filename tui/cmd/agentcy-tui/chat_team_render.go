package main

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// formatTokens shortens large token counts into compact k/M labels.
func formatTokens(count int64) string {
	switch {
	case count >= 1000000:
		return fmt.Sprintf("%.1fM", float64(count)/1000000.0)
	case count >= 1000:
		return fmt.Sprintf("%.1fk", float64(count)/1000.0)
	default:
		return fmt.Sprintf("%d", count)
	}
}

// usageBar renders an 8-cell visual meter for a percentage consumed.
func usageBar(usedPercent float64) string {
	clamped := max(0.0, min(100.0, usedPercent))
	filled := int(math.Round(clamped / 100.0 * 8.0))
	return strings.Repeat("▓", filled) + strings.Repeat("░", 8-filled)
}

// providerForModel returns a recognizable provider prefix for a model identifier, or "".
func providerForModel(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(lower, "claude"),
		strings.HasPrefix(lower, "opus"),
		strings.HasPrefix(lower, "sonnet"),
		strings.HasPrefix(lower, "haiku"),
		strings.HasPrefix(lower, "fable"):
		return "anthropic"
	case strings.HasPrefix(lower, "gemini"),
		strings.HasPrefix(lower, "neon"),
		strings.HasPrefix(lower, "argon"):
		return "google"
	case strings.HasPrefix(lower, "glm"):
		return "zai"
	case strings.HasPrefix(lower, "grok"):
		return "xai"
	case strings.HasPrefix(lower, "gpt"),
		strings.HasPrefix(lower, "codex"),
		strings.HasPrefix(lower, "o1"),
		strings.HasPrefix(lower, "o3"),
		strings.HasPrefix(lower, "o4"):
		return "openai"
	case strings.HasPrefix(lower, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(lower, "qwen"):
		return "alibaba"
	case strings.HasPrefix(lower, "mistral"),
		strings.HasPrefix(lower, "codestral"):
		return "mistral"
	}
	return ""
}

// formatProviderModel formats a declared model string with its provider prefix (e.g. "anthropic/claude-sonnet-4-6").
func formatProviderModel(raw string) string {
	cleaned := strings.TrimSpace(cleanLine(raw))
	if cleaned == "" {
		return ""
	}
	if strings.Contains(cleaned, "/") {
		return cleaned
	}
	if provider := providerForModel(cleaned); provider != "" {
		return provider + "/" + cleaned
	}
	return cleaned
}

// modelVariantTokens lists recognized model variant words that refine a family name in a slot label.
var modelVariantTokens = map[string]bool{
	"opus": true, "sonnet": true, "haiku": true, "fable": true,
	"flash": true, "pro": true, "ultra": true, "nano": true,
	"neon": true, "argon": true, "mini": true, "codex": true,
}

// inferProviderModelFromName infers a "provider/model" label when a participant's name identifies a known model family.
func inferProviderModelFromName(name string) string {
	words := strings.FieldsFunc(strings.ToLower(cleanLine(name)), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '/'
	})
	for index, word := range words {
		provider := providerForModel(word)
		if provider == "" {
			continue
		}
		family := word
		switch word {
		case "opus", "sonnet", "haiku", "fable":
			family = "claude-" + word
		case "neon", "argon":
			family = "gemini-" + word
		}
		if index+1 < len(words) && modelVariantTokens[words[index+1]] && !strings.HasSuffix(family, words[index+1]) {
			family += "-" + words[index+1]
		}
		return provider + "/" + family
	}
	return ""
}

// memberProviderModel returns the declared or inferred "provider/model" context for a non-human member.
func memberProviderModel(name string, member MemberStatus) string {
	if member.Role == "human" {
		return ""
	}
	if member.Usage != nil && member.Usage.Model != "" {
		return formatProviderModel(member.Usage.Model)
	}
	return inferProviderModelFromName(name)
}

// rotateHintPercent is the context fill at which the core tells a member to post a checkpoint
// and the team panel hints at rotating the member.
const rotateHintPercent = 75

// canRotate reports whether the `r` key can replace the member: the chat is open and the member
// is a live agent, not invited, retired, or the human.
func canRotate(member MemberStatus, chatOpen bool) bool {
	return chatOpen && member.Role != "human" && member.State != "invited" && member.State != "retired"
}

// memberUsageText returns a member's budget or token-spend detail and the style to draw it in.
// It ends with the member's context window fill (`ctx 62%`) when the core reported one, and
// with the rotation hint (`r: rotate`) from rotateHintPercent on when rotatable is true.
func memberUsageText(usage *MemberUsage, rotatable bool) (string, lipgloss.Style) {
	text, style := memberSpendText(usage)
	if usage.ContextPercent != nil {
		text += detailSeparator + fmt.Sprintf("ctx %d%%", *usage.ContextPercent)
		if rotatable && *usage.ContextPercent >= rotateHintPercent {
			text += detailSeparator + "r: rotate"
		}
	}
	return text, style
}

// memberSpendText returns a member's budget or token-spend detail and the style to draw it in.
func memberSpendText(usage *MemberUsage) (string, lipgloss.Style) {
	if usage.UsedPercent != nil && usage.RemainingTokens != nil {
		bar := usageBar(*usage.UsedPercent)
		text := fmt.Sprintf("%s %.0f%% · %s left", bar, *usage.UsedPercent, formatTokens(*usage.RemainingTokens))
		if usage.Status == "warning" || usage.Status == "exhausted" {
			return text, warnStyle
		}
		return text, okStyle
	}
	if usage.ActualTokens == nil {
		return fmt.Sprintf("%s tok est", formatTokens(usage.EstimatedTokens)), dimStyle
	}
	text := formatTokens(*usage.ActualTokens) + " tok"
	if cached := usage.CacheReadTokens + usage.CacheCreationTokens; cached > 0 {
		text += detailSeparator + formatTokens(cached) + " cached"
	}
	text += detailSeparator + "est " + formatTokens(usage.EstimatedTokens)
	return text, dimStyle
}

// memberUsageLines formats a member's budget or token spend for the team panel, wrapped to
// width columns. It returns no lines for a member without usage.
func memberUsageLines(usage *MemberUsage, width int, rotatable bool) []string {
	if usage == nil {
		return nil
	}
	text, style := memberUsageText(usage, rotatable)
	lines := wrapDetail(text, width)
	for index, line := range lines {
		lines[index] = style.Render(line)
	}
	return lines
}

// conversationUsageLines formats the whole chat's token spend for the team panel footer.
func conversationUsageLines(usage *ConversationUsage, width int) []string {
	if usage == nil {
		return nil
	}
	detail := fmt.Sprintf("%s actual", formatTokens(usage.ActualTokens))
	if usage.EstimatedMembers > 0 {
		detail += fmt.Sprintf(" · %s est (%d unreported)", formatTokens(usage.EstimatedTokens), usage.EstimatedMembers)
	}
	if usage.CachedTokens > 0 {
		detail += detailSeparator + formatTokens(usage.CachedTokens) + " cached"
	}
	lines := []string{" " + headStyle.Render("CHAT TOKENS") + " " + formatTokens(usage.TotalTokens)}
	for _, part := range wrapDetail(detail, width-2) {
		lines = append(lines, " "+dimStyle.Render(part))
	}
	return append(lines, "")
}

// memberDetailIndent is the columns a member detail line loses to its indent and margin.
const memberDetailIndent = 4

// memberLabel returns the name the team panel shows for a member.
func memberLabel(name string, member MemberStatus) string {
	if member.Role == "human" {
		return "You"
	}
	return cleanLine(name)
}

// memberHeader returns a member's styled name and role, wrapped to the team panel width.
func memberHeader(name string, member MemberStatus, width int) []string {
	nameStyle := roleStyle(member.Role)
	if member.State == "retired" {
		nameStyle = dimStyle
	}
	return wrapWithTail(memberLabel(name, member), nameStyle.Render, cleanLine(member.Role), dimStyle.Render, width-memberDetailIndent)
}

// prefixMemberHeader puts the state glyph before the first header line and indents the rest.
func prefixMemberHeader(glyph string, header []string) []string {
	lines := make([]string, 0, len(header))
	for index, line := range header {
		if index == 0 {
			lines = append(lines, glyph+" "+line)
			continue
		}
		lines = append(lines, "  "+line)
	}
	return lines
}

// copyPromptButton draws an invited member's copy button with a label that fits a team
// panel of width columns, and returns where the button is.
func (m model) copyPromptButton(name string, width int) (string, []span) {
	label := "Copy join prompt"
	// The button line has a three-column indent and one column of padding on each side.
	if ansi.StringWidth(label)+5 > width {
		label = "Copy prompt"
	}
	return m.buttons(button{id: "copy:" + name, label: label})
}

// memberBlock renders one member's lines with selection or hover highlight.
func (m model) memberBlock(name string, member MemberStatus, selected string, width int) []string {
	chatOpen := !m.chat.loaded || m.chat.view.Status.Open
	glyph, detail := memberStateForChat(member, chatOpen, m.chat.tasks.numbers)
	block := prefixMemberHeader(glyph, memberHeader(name, member, width))
	if providerModel := memberProviderModel(name, member); providerModel != "" {
		block = append(block, "  "+dimStyle.Render(ansi.Truncate(providerModel, max(width-3, 1), "…")))
	}
	for _, part := range wrapDetail(detail, width-memberDetailIndent) {
		block = append(block, "  "+dimStyle.Render(part))
	}
	for _, usageLine := range memberUsageLines(member.Usage, width-memberDetailIndent, canRotate(member, chatOpen)) {
		block = append(block, "  "+usageLine)
	}
	if line := goalMemberLine(member.Goal, member.GoalState, width-memberDetailIndent); line != "" {
		block = append(block, "  "+line)
	}
	if chatOpen && member.State == "invited" && member.LaunchState == "" {
		copyButton, _ := m.copyPromptButton(name, width)
		block = append(block, "  "+copyButton)
	}
	switch {
	case name == selected && m.chat.focus == focusTeam:
		for index, line := range block {
			block[index] = fill(accentStyle.Render("▎")+line, width, colorSelect)
		}
	case m.hover == "member:"+name:
		for index, line := range block {
			block[index] = fill(dimStyle.Render("▎")+line, width, colorBand)
		}
	default:
		for index, line := range block {
			block[index] = " " + line
		}
	}
	return block
}

// taskStateLabel returns the state shown after an open task in the team panel and the
// function that styles it.
func taskStateLabel(member MemberStatus, task OpenTask) (string, func(...string) string) {
	switch {
	case member.State == "retired":
		return "archived", dimStyle.Render
	case isLaunchEnded(member.LaunchState):
		return "run " + strings.ReplaceAll(member.LaunchState, "_", " "), dimStyle.Render
	case task.Blocked != nil && *task.Blocked:
		return "blocked", warnStyle.Render
	case member.State == "invited":
		return "waiting to join", dimStyle.Render
	case task.Overdue:
		return "overdue", warnStyle.Render
	}
	return "open", dimStyle.Render
}

// taskLines formats one open task for the team panel, wrapped under its task number.
func (m model) taskLines(label string, member MemberStatus, task OpenTask, width int) []string {
	number := m.chat.tasks.numbers.label(task.ID)
	indent := strings.Repeat(" ", ansi.StringWidth(number)+1)
	room := width - 2 - ansi.StringWidth(indent)
	hovered := m.hover == fmt.Sprintf("team-task:%d", task.ID)
	state, renderState := taskStateLabel(member, task)
	var lines []string
	for index, text := range wrapWithTail(label, nil, state, renderState, room) {
		line := indent + text
		if index == 0 {
			line = accentStyle.Render(number) + " " + text
		}
		if hovered {
			lines = append(lines, fill(accentStyle.Render("▎")+line, width, colorBand))
			continue
		}
		lines = append(lines, " "+line)
	}
	return lines
}

// archivedHoverID is the hover id of the ARCHIVED section header in the team panel.
const archivedHoverID = "team-archived"

// archivedHeader draws the clickable ARCHIVED section header with its collapse marker.
func (m model) archivedHeader(count int, width int) string {
	title := "▾ ARCHIVED"
	if m.archivedCollapsed {
		title = fmt.Sprintf("▸ ARCHIVED (%d)", count)
	}
	if m.hover == archivedHoverID {
		return fill(dimStyle.Render("▎")+headStyle.Render(title), width, colorBand)
	}
	return " " + headStyle.Render(title)
}

// teamView draws the visible part of the team panel, scrolled by teamScroll, with a
// scrollbar in the last column while the panel is taller than its view.
func (m model) teamView(width int, height int) []string {
	lines := m.teamContent(width, height)
	offset := m.teamScrollOffset(height)
	visible := lines[offset:min(offset+height, len(lines))]
	if len(lines) <= height || width < 2 {
		return visible
	}
	bar := scrollbar(len(lines), height, offset)
	for row := range visible {
		visible[row] = pad(visible[row], width-1) + bar[row]
	}
	return visible
}

// scrollTeamToBarRow scrolls the team panel so the scrollbar thumb centers on a bar row.
func (m model) scrollTeamToBarRow(barRow int, height int) model {
	total := len(m.teamContent(m.teamCols, height))
	hiddenRows := total - height
	thumbSize := max(height*height/max(total, 1), 1)
	track := height - thumbSize
	if hiddenRows <= 0 || track <= 0 {
		return m
	}
	thumbTop := min(max(barRow-thumbSize/2, 0), track)
	m.chat.teamScroll = (thumbTop*hiddenRows + track/2) / track
	return m
}

// teamScrollOffset returns teamScroll kept in range for a team panel of height rows.
func (m model) teamScrollOffset(height int) int {
	hidden := len(m.teamContent(m.teamCols, height)) - height
	return min(max(m.chat.teamScroll, 0), max(hidden, 0))
}

// scrollTeamBy scrolls the team panel by lines, positive toward the bottom.
func (m model) scrollTeamBy(lines int, height int) model {
	m.chat.teamScroll = m.teamScrollOffset(height) + lines
	m.chat.teamScroll = m.teamScrollOffset(height)
	return m
}

// revealSelectedMember scrolls the team panel so the selected member block is visible.
func (m model) revealSelectedMember(height int) model {
	selected := m.selectedMember()
	offset := m.teamScrollOffset(height)
	for index, block := range m.teamRows() {
		if block.name != selected {
			continue
		}
		bottom := block.top + block.size
		if index == 0 {
			// The first member also brings the TEAM heading back into view.
			offset = 0
		} else if block.top < offset {
			offset = block.top
		} else if bottom > offset+height {
			offset = bottom - height
		}
	}
	m.chat.teamScroll = offset
	m.chat.teamScroll = m.teamScrollOffset(height)
	return m
}

// teamContent draws the whole team panel: active members, a collapsible ARCHIVED section
// for retired members, and open tasks. The footer sits at the bottom of height rows, or
// right after the members when they do not fit.
func (m model) teamContent(width int, height int) []string {
	members := m.chat.view.Status.Members
	active, archived := partitionMembers(members)
	lines := []string{" " + headStyle.Render("TEAM"), ""}
	selected := m.selectedMember()
	appendGroup := func(names []string, drawMembers bool) {
		for _, name := range names {
			member := members[name]
			if drawMembers {
				lines = append(lines, m.memberBlock(name, member, selected, width)...)
				lines = append(lines, "")
			}
		}
	}
	appendGroup(active, true)
	if len(archived) > 0 {
		lines = append(lines, m.archivedHeader(len(archived), width), "")
		appendGroup(archived, !m.archivedCollapsed)
	}
	footer, _ := m.teamFooter(width)
	for len(lines)+len(footer) < height {
		lines = append(lines, "")
	}
	return append(lines, footer...)
}

// teamFooter draws the station line, the token usage, the balance warning, the open tasks
// and the invite button. It also returns the footer row of every open task line.
func (m model) teamFooter(width int) ([]string, []teamTaskRow) {
	footer := stationLines(m.chat.view.Status.Station, width)
	footer = append(footer, conversationUsageLines(m.chat.view.Status.TokenUsage, width)...)
	footer = append(footer, tokenBalanceLines(m.chat.view.Status.TokenBalance, width)...)
	footer, rows := m.appendOpenTasks(footer, width)
	if m.chat.view.Status.Open {
		invite, _ := m.buttons(button{id: "invite-member", label: "+ Invite member"})
		footer = append(footer, "", " "+invite)
	}
	return footer, rows
}

// tokenBalanceLines draws the token balance warning, or nothing when the team is balanced.
func tokenBalanceLines(balance *TokenBalance, width int) []string {
	if balance == nil || balance.Balanced {
		return nil
	}
	summary := fmt.Sprintf("gap %.0f%%", balance.ImbalanceGapPercent)
	if len(balance.Preferred) > 0 {
		summary += detailSeparator + "prefer " + cleanLine(balance.Preferred[0])
	}
	lines := []string{" " + warnStyle.Render("▲ TOKEN BALANCE")}
	for _, part := range wrapDetail(summary, width-2) {
		lines = append(lines, " "+dimStyle.Render(part))
	}
	return append(lines, "")
}

// appendOpenTasks appends the OPEN TASKS heading and every open task line to footer. It
// also returns the footer row of every open task line.
func (m model) appendOpenTasks(footer []string, width int) ([]string, []teamTaskRow) {
	members := m.chat.view.Status.Members
	active, archived := partitionMembers(members)
	var rows []teamTaskRow
	for _, name := range append(active, archived...) {
		member := members[name]
		for _, task := range member.OpenTasks {
			if len(rows) == 0 {
				footer = append(footer, " "+headStyle.Render("OPEN TASKS"))
			}
			for _, line := range m.taskLines(memberLabel(name, member), member, task, width) {
				rows = append(rows, teamTaskRow{id: task.ID, row: len(footer)})
				footer = append(footer, line)
			}
		}
	}
	return footer, rows
}

// teamRow places one member block in the team panel.
type teamRow struct {
	name string
	top  int
	size int
	// copyRow is the row of the "copy join prompt" line, or -1.
	copyRow int
}

// teamRows returns where teamView draws each member, so a click can find the member.
func (m model) teamRows() []teamRow {
	rows, _ := m.teamLayout()
	return rows
}

// teamLayout returns where teamView draws each member and the row of the ARCHIVED section
// header, or -1 when no member is archived. It assumes the panel is teamCols wide.
func (m model) teamLayout() ([]teamRow, int) {
	members := m.chat.view.Status.Members
	chatOpen := !m.chat.loaded || m.chat.view.Status.Open
	active, archived := partitionMembers(members)
	var rows []teamRow
	top := 2
	addGroup := func(names []string) {
		for _, name := range names {
			member := members[name]
			_, detail := memberStateForChat(member, chatOpen, m.chat.tasks.numbers)
			size := len(memberHeader(name, member, m.teamCols)) + len(wrapDetail(detail, m.teamCols-memberDetailIndent))
			if memberProviderModel(name, member) != "" {
				size++
			}
			size += len(memberUsageLines(member.Usage, m.teamCols-memberDetailIndent, canRotate(member, chatOpen)))
			if member.Goal != "" {
				size++
			}
			row := teamRow{name: name, top: top, size: size, copyRow: -1}
			if chatOpen && member.State == "invited" && member.LaunchState == "" {
				row.copyRow = top + size
				row.size++
			}
			rows = append(rows, row)
			top += row.size + 1
		}
	}
	addGroup(active)
	if len(archived) == 0 {
		return rows, -1
	}
	headerRow := top
	if !m.archivedCollapsed {
		top += 2
		addGroup(archived)
	}
	return rows, headerRow
}

// teamTaskRow places one open task line in the team panel footer.
type teamTaskRow struct {
	id  int64
	row int
}

// teamTaskRows returns the body row of each open task line drawn in teamView. A wrapped
// task has one entry per line.
func (m model) teamTaskRows(height int) []teamTaskRow {
	footer, rows := m.teamFooter(m.teamCols)
	if len(rows) == 0 {
		return nil
	}
	teamRows, archivedHeaderRow := m.teamLayout()
	memberLines := max(2, archivedHeaderRow+2)
	for _, row := range teamRows {
		memberLines = max(memberLines, row.top+row.size+1)
	}
	footerStart := max(height-len(footer), memberLines)
	for index := range rows {
		rows[index].row += footerStart
	}
	return rows
}

// isLaunchEnded reports whether a fresh-run assignment is no longer active.
func isLaunchEnded(launchState string) bool {
	return launchState != "" &&
		launchState != "queued" &&
		launchState != "starting" &&
		launchState != "running"
}

// memberState returns a glyph that reads without color and a one-line detail for an open chat.
func memberState(member MemberStatus) (string, string) {
	return memberStateForChat(member, true, nil)
}

// memberStateForChat returns a glyph and one-line detail reflecting current launch and conversation state.
func memberStateForChat(member MemberStatus, chatOpen bool, numbers taskNumbers) (string, string) {
	blockedTask := int64(0)
	for _, task := range member.OpenTasks {
		if task.Blocked != nil && *task.Blocked {
			blockedTask = task.ID
		}
	}
	switch {
	case member.Role == "human":
		return roleStyle("human").Render("◆"), "you, through this window"
	case member.State == "retired":
		return dimStyle.Render("✕"), "archived"
	case isLaunchEnded(member.LaunchState):
		if member.LaunchState == "finished" {
			if member.State == "done" {
				return dimStyle.Render("○"), "done"
			}
			if member.State == "invited" {
				return dimStyle.Render("✕"), "launch finished"
			}
			return dimStyle.Render("○"), "run finished"
		}
		return dimStyle.Render("✕"), "launch " + strings.ReplaceAll(member.LaunchState, "_", " ")
	case !chatOpen:
		if member.State == "invited" {
			return dimStyle.Render("◌"), "never joined"
		}
		if member.State == "done" {
			return dimStyle.Render("○"), "done"
		}
		return dimStyle.Render("○"), member.State
	case blockedTask != 0:
		return warnStyle.Render("▲"), "blocked on task " + numbers.label(blockedTask)
	case member.State == "blocked":
		return warnStyle.Render("▲"), "blocked"
	case member.State == "invited" && member.LaunchState != "":
		return accentStyle.Render("◐"), "plugin " + member.LaunchState
	case member.State == "invited":
		return dimStyle.Render("◌"), "not joined yet"
	}
	detail := member.State
	if len(member.OpenTasks) == 1 {
		detail = "working on " + numbers.label(member.OpenTasks[0].ID)
	} else if len(member.OpenTasks) > 1 {
		detail = fmt.Sprintf("working on %d tasks", len(member.OpenTasks))
	} else if member.State == "done" {
		if member.Listening {
			return okStyle.Render("●"), "done · listening"
		}
		return dimStyle.Render("○"), "done"
	}
	if member.Listening {
		detail += " · listening"
	} else if member.Connected {
		detail += " · connected"
	}
	if member.IdleSeconds != nil {
		detail += " · active " + idle(*member.IdleSeconds) + " ago"
		if !member.Connected && !member.Listening && *member.IdleSeconds >= staleMemberIdleSeconds {
			return dimStyle.Render("●"), detail
		}
	}
	return okStyle.Render("●"), detail
}
