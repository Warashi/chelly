/*
Copyright © 2026 Shinnosuke Sawada-Dazai <3600530+Warashi@users.noreply.github.com>

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package tui

import (
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

const (
	columnGap = 2
	shortHead = 12
	minTable  = 2
)

// View draws the screen. With a known height, the table scrolls to keep
// the selected row, and the status and help stay on screen.
func (m Model) View() tea.View {
	title, header, bottomHelp := "chelly handoffs by name", []string{"NAME", "STATE", "REPOSITORIES"}, help

	switch m.view {
	case viewClones:
		title, header = "chelly handoff clones", []string{"REPO", "NAME", "STATE", "HEAD", "BRANCH"}
	case viewRepos:
		title, header, bottomHelp = "repositories under the ghq roots", []string{"  REPOSITORY", "HANDOFFS"}, repoHelp
	case viewNames:
	}

	top := []string{title, m.filterLine()}
	rows := m.rows()
	body, current := m.table(header, rows), m.cursor(rows)+1

	bottom := []string{"", m.status, bottomHelp}

	switch {
	case m.menu != nil:
		bottom = append([]string{""}, m.menu.lines()...)
	case m.picker != nil:
		top[0] = m.picker.title
		body, current = m.picker.lines(), m.picker.cursor+1
		bottom = []string{"", m.status, "j/k move  enter choose  esc back"}
	}

	if m.height > 0 {
		body = window(body, current, m.height-len(top)-len(bottom))
	}

	// The table marks the selected row with "> " and no other line of it
	// starts so; the mark stays for terminals without reverse video.
	selected := slices.IndexFunc(body, func(line string) bool { return strings.HasPrefix(line, "> ") })

	lines := slices.Concat(top, body, bottom)
	for i, line := range lines {
		lines[i] = m.fit(line)
	}

	if selected >= 0 {
		line := &lines[len(top)+selected]
		*line = "\x1b[7m" + runewidth.FillRight(*line, m.width) + "\x1b[m"
	}

	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true

	return view
}

func (m Model) table(header []string, rows []row) []string {
	switch {
	case m.entries == nil, m.view == viewRepos && m.repos == nil:
		return []string{"loading"}
	case len(rows) == 0 && m.filter != "":
		return []string{"no rows match /" + m.filter}
	case len(rows) == 0:
		return []string{"no clones"}
	}

	cells := [][]string{header}
	for _, r := range rows {
		cells = append(cells, r.cells)
	}

	return table(cells, m.cursor(rows)+1)
}

// window keeps the header line and the rows around current that fit in room.
func window(lines []string, current, room int) []string {
	room = max(room, minTable)
	if len(lines) <= room {
		return lines
	}

	rows := room - 1
	start := min(max(1, current-rows+1), len(lines)-rows)

	return append([]string{lines[0]}, lines[start:start+rows]...)
}

// table pads the cells to the display width of their columns and marks
// the row at index current.
func table(rows [][]string, current int) []string {
	widths := make([]int, len(rows[0]))

	for _, row := range rows {
		for i, cell := range row {
			row[i] = clean(cell)
			widths[i] = max(widths[i], runewidth.StringWidth(row[i]))
		}
	}

	lines := make([]string, 0, len(rows))

	for index, row := range rows {
		var line strings.Builder

		if index == current {
			line.WriteString("> ")
		} else {
			line.WriteString("  ")
		}

		for i, cell := range row {
			line.WriteString(runewidth.FillRight(cell, widths[i]+columnGap))
		}

		lines = append(lines, strings.TrimRight(line.String(), " "))
	}

	return lines
}

// fit cleans a line and cuts it to the terminal width.
func (m Model) fit(line string) string {
	line = clean(line)
	if m.width > 0 {
		line = runewidth.Truncate(line, m.width, "…")
	}

	return line
}

// clean replaces control characters, which would reach the terminal as
// escape sequences: names, branches, titles, and output come from others.
func clean(text string) string {
	return strings.Map(func(char rune) rune {
		switch {
		case char == '\t':
			return ' '
		case unicode.IsControl(char):
			return '?'
		default:
			return char
		}
	}, text)
}
