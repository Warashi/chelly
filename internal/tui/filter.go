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

	tea "charm.land/bubbletea/v2"
)

// filterStart handles the keys that start and clear the filter outside its
// input.
func (m Model) filterStart(key string) (Model, bool) {
	switch key {
	case "/":
		m.filtering = true
	case keyEscape:
		m.filter = ""
	default:
		return m, false
	}

	return m, true
}

// filterKey edits the filter while it takes input, so that the letters
// typed do not run operations. Enter keeps the filter, esc drops it.
func (m Model) filterKey(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case keyEscape:
		m.filter, m.filtering = "", false
	case "enter":
		m.filtering = false
	case "backspace":
		runes := []rune(m.filter)
		m.filter = string(runes[:max(0, len(runes)-1)])
	default:
		m.filter += msg.Text
	}

	return m, nil
}

// filtered keeps the rows with a cell containing the filter, ignoring case.
func (m Model) filtered(rows []row) []row {
	if m.filter == "" {
		return rows
	}

	filter := strings.ToLower(m.filter)

	return slices.DeleteFunc(rows, func(r row) bool {
		return !slices.ContainsFunc(r.cells, func(cell string) bool {
			return strings.Contains(strings.ToLower(cell), filter)
		})
	})
}

// filterLine shows the filter under the title while it is set or edited.
func (m Model) filterLine() string {
	if !m.filtering && m.filter == "" {
		return ""
	}

	line := "/" + m.filter
	if m.filtering {
		line += "_"
	}

	return line
}
