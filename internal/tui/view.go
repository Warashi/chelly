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
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/mattn/go-runewidth"
)

const (
	columnGap = 2
	shortHead = 12
	minOutput = 3
	minTable  = 2
)

// View draws the screen. With a known height, the table scrolls to keep
// the selected row, and the prompt, status, and help stay on screen.
func (m Model) View() tea.View {
	title := "chelly handoffs"
	if m.busy != "" {
		title += "  [" + m.busy + "…]"
	}

	top := []string{title, ""}
	body, current := m.entryRows(), m.cursor+1

	if m.mode == modePulls {
		top = append(top, "pull requests of "+m.pullRepo)
		body, current = m.pullRows(), m.pullCursor+1
	}

	bottom := []string{""}
	if m.mode == modeConfirm {
		bottom = append(bottom, m.confirm.prompt)
	} else if m.status != "" {
		bottom = append(bottom, m.status)
	}

	output, help := m.output, []string{"", m.help()}

	if m.height > 0 {
		room := m.height - len(top) - len(bottom) - len(help)
		output = output[len(output)-min(len(output), max(minOutput, room-len(body))):]
		body = window(body, current, room-len(output))
	}

	lines := slices.Concat(top, body, bottom, output, help)
	for i, line := range lines {
		lines[i] = m.fit(line)
	}

	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true

	return view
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

func (m Model) entryRows() []string {
	if len(m.entries) == 0 {
		return []string{"no clones"}
	}

	rows := [][]string{{"REPO", "NAME", "STATE", "HEAD", "BRANCH"}}
	for _, entry := range m.entries {
		rows = append(rows, []string{
			entry.Repo, entry.Name, string(entry.State), entry.Head[:min(len(entry.Head), shortHead)], entry.Branch,
		})
	}

	return table(rows, m.cursor+1)
}

func (m Model) pullRows() []string {
	if len(m.pulls) == 0 {
		return []string{"no open pull requests"}
	}

	rows := [][]string{{"#", "TITLE", "AUTHOR", "BRANCH", ""}}

	for _, pull := range m.pulls {
		draft := ""
		if pull.IsDraft {
			draft = "draft"
		}

		rows = append(rows, []string{"#" + strconv.Itoa(pull.Number), pull.Title, pull.Author.Login, pull.Branch, draft})
	}

	return table(rows, m.pullCursor+1)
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

func (m Model) help() string {
	switch m.mode {
	case modeConfirm:
		return "y confirm  any other key cancels"
	case modePulls:
		return "enter create clone  j/k move  esc back"
	case modeList:
	}

	parts := make([]string, 0, len(helpOrder))
	for _, key := range helpOrder {
		parts = append(parts, key+" "+listKeys[key].help)
	}

	return strings.Join(parts, "  ")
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
