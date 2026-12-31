package main

import tea "charm.land/bubbletea/v2"

// modalOverlay describes one modal window layered over the active screen. modalOverlays
// lists them from topmost to bottommost so key routing, mouse routing, help hints, zones,
// and drawing all follow one consistent z-order.
type modalOverlay struct {
	open        func(model) bool
	key         func(model, tea.KeyPressMsg) (tea.Model, tea.Cmd)
	help        func(model) []hint
	draw        func(model, []string) []string
	updateInput func(model, tea.Msg) (tea.Model, tea.Cmd)
	click       func(model, tea.Mouse) (tea.Model, tea.Cmd, bool)
	hintZones   bool
	typing      func(model) bool
}

// modalOverlays returns the single z-order table for modal windows, topmost first. View
// draws them in reverse order so the highest-priority overlay sits on top.
func modalOverlays() []modalOverlay {
	return []modalOverlay{
		{
			open: func(m model) bool { return m.popup.kind != popupNone },
			key:  func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.popupKey(msg) },
			help: func(model) []hint { return []hint{{"esc", "dismiss"}} },
			draw: func(m model, body []string) []string { return m.drawPopup(body) },
		},
		{
			open:      func(m model) bool { return m.keysPanel.open },
			key:       func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.keysPanelInput(msg) },
			help:      func(m model) []hint { return m.keysPanelHelp() },
			draw:      func(m model, body []string) []string { return m.drawKeysPanel(body) },
			hintZones: true,
			click: func(m model, mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
				if id := m.zoneAt(mouse.X, mouse.Y); id != "" {
					next, cmd := m.clickZone(id)
					return next, cmd, true
				}
				return m, nil, true
			},
		},
		{
			open: func(m model) bool { return m.taskAlert.open },
			key:  func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.taskAlertKey(msg) },
			help: func(m model) []hint { return m.taskAlertHelp() },
			draw: func(m model, body []string) []string { return m.drawTaskAlert(body) },
			click: func(m model, _ tea.Mouse) (tea.Model, tea.Cmd, bool) {
				return m, nil, true
			},
		},
		{
			open:      func(m model) bool { return m.contextMenu.open },
			key:       func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.contextMenuKey(msg) },
			help:      func(m model) []hint { return m.contextMenuHelp() },
			draw:      func(m model, body []string) []string { return m.drawContextMenu(body) },
			hintZones: true,
			click: func(m model, mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
				if mouse.Button == tea.MouseRight {
					next, cmd := m.onRightClick(mouse)
					return next, cmd, true
				}
				if mouse.Button != tea.MouseLeft {
					return m, nil, true
				}
				if mouse.Y == m.height-1 {
					if id := m.zoneAt(mouse.X, mouse.Y); id != "" {
						next, cmd := m.clickZone(id)
						return next, cmd, true
					}
				}
				next, cmd := m.clickContextMenu(mouse.X, mouse.Y)
				return next, cmd, true
			},
		},
		{
			open:      func(m model) bool { return m.cores.open },
			key:       func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.coresKey(msg) },
			help:      func(m model) []hint { return m.coresHelp() },
			draw:      func(m model, body []string) []string { return m.drawCores(body) },
			hintZones: true,
			updateInput: func(m model, _ tea.Msg) (tea.Model, tea.Cmd) {
				return m, nil
			},
			click: func(m model, mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
				return m.clickOverlayList(mouse, m.clickCores)
			},
		},
		{
			open:      func(m model) bool { return m.concepts.open },
			key:       func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.conceptsKey(msg) },
			help:      func(m model) []hint { return m.conceptsHelp() },
			draw:      func(m model, body []string) []string { return m.drawConcepts(body) },
			hintZones: true,
			updateInput: func(m model, _ tea.Msg) (tea.Model, tea.Cmd) {
				return m, nil
			},
			click: func(m model, mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
				return m.clickOverlayList(mouse, m.clickConcepts)
			},
		},
		{
			open:   func(m model) bool { return m.goal.open },
			key:    func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.goalKey(msg) },
			help:   func(model) []hint { return []hint{{"⏎", "save goal"}, {"tab", "state"}, {"esc", "cancel"}} },
			draw:   func(m model, body []string) []string { return m.drawGoal(body) },
			typing: func(model) bool { return true },
			updateInput: func(m model, msg tea.Msg) (tea.Model, tea.Cmd) {
				var command tea.Cmd
				m.goal.input, command = m.goal.input.Update(msg)
				return m, command
			},
			click: func(m model, _ tea.Mouse) (tea.Model, tea.Cmd, bool) {
				return m, nil, true
			},
		},
		{
			open:   func(m model) bool { return m.rename.open },
			key:    func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.renameKey(msg) },
			help:   func(model) []hint { return []hint{{"⏎", "rename"}, {"esc", "cancel"}} },
			draw:   func(m model, body []string) []string { return m.drawRename(body) },
			typing: func(model) bool { return true },
			updateInput: func(m model, msg tea.Msg) (tea.Model, tea.Cmd) {
				var command tea.Cmd
				m.rename.input, command = m.rename.input.Update(msg)
				return m, command
			},
			click: func(m model, _ tea.Mouse) (tea.Model, tea.Cmd, bool) {
				return m, nil, true
			},
		},
		{
			open:      func(m model) bool { return m.teamsWindow.open },
			key:       func(m model, msg tea.KeyPressMsg) (tea.Model, tea.Cmd) { return m.teamsKey(msg) },
			help:      func(m model) []hint { return m.teamsHelp() },
			draw:      func(m model, body []string) []string { return m.drawTeams(body) },
			hintZones: true,
			typing:    func(m model) bool { return m.teamsWindow.naming },
			updateInput: func(m model, msg tea.Msg) (tea.Model, tea.Cmd) {
				var command tea.Cmd
				if m.teamsWindow.naming {
					m.teamsWindow.name, command = m.teamsWindow.name.Update(msg)
				}
				return m, command
			},
			click: func(m model, mouse tea.Mouse) (tea.Model, tea.Cmd, bool) {
				if mouse.Button != tea.MouseLeft {
					return m, nil, true
				}
				if id := m.zoneAt(mouse.X, mouse.Y); id != "" {
					next, cmd := m.clickZone(id)
					return next, cmd, true
				}
				next, cmd := m.clickTeams(mouse.X, mouse.Y-1, max(m.height-2, 1))
				return next, cmd, true
			},
		},
	}
}

// activeOverlay returns the topmost open modal overlay, if any.
func (m model) activeOverlay() (modalOverlay, bool) {
	for _, overlay := range modalOverlays() {
		if overlay.open(m) {
			return overlay, true
		}
	}
	return modalOverlay{}, false
}

// drawOverlays renders every open modal overlay from bottommost to topmost.
func (m model) drawOverlays(body []string) []string {
	overlays := modalOverlays()
	for index := len(overlays) - 1; index >= 0; index-- {
		if overlays[index].open(m) {
			body = overlays[index].draw(m, body)
		}
	}
	return body
}

// clickOverlayList routes a mouse click on a list modal (cores or concepts): right-click
// opens its context menu, left-click hits a hint zone or delegates to bodyClick.
func (m model) clickOverlayList(mouse tea.Mouse, bodyClick func(int, int, int) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd, bool) {
	if mouse.Button == tea.MouseRight {
		next, cmd := m.onRightClick(mouse)
		return next, cmd, true
	}
	if mouse.Button != tea.MouseLeft {
		return m, nil, true
	}
	if id := m.zoneAt(mouse.X, mouse.Y); id != "" {
		next, cmd := m.clickZone(id)
		return next, cmd, true
	}
	next, cmd := bodyClick(mouse.X, mouse.Y-1, max(m.height-2, 1))
	return next, cmd, true
}
