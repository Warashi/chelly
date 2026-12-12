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

// Package tui is a full-screen view of the handoff clones. It runs chelly
// itself for every operation, so it adds no behavior of its own.
package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Options configures the screen.
type Options struct {
	// Self is the chelly executable the operations run.
	Self string
}

// Run shows the screen until the user quits.
func Run(ctx context.Context, opts Options) error {
	program := tea.NewProgram(New(opts), tea.WithContext(ctx))
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("running the screen: %w", err)
	}

	return nil
}

// Model is the state of the screen.
type Model struct {
	opts Options
}

// New returns the screen before anything is loaded.
func New(opts Options) Model {
	return Model{opts: opts}
}

// Init starts nothing yet.
func (m Model) Init() tea.Cmd {
	return nil
}

// Update handles one message.
//
//nolint:ireturn // bubbletea requires tea.Model
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && (key.String() == "q" || key.String() == "ctrl+c") {
		return m, tea.Quit
	}

	return m, nil
}

// View draws the screen.
func (m Model) View() tea.View {
	var screen strings.Builder

	screen.WriteString("chelly handoffs\n\nq quit\n")

	view := tea.NewView(screen.String())
	view.AltScreen = true

	return view
}
