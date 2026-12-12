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

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
)

// Options configures the screen.
type Options struct {
	// Self is the chelly executable the operations run.
	Self string
	// GH is the gh executable that lists pull requests.
	GH string
	// Repo is the repository the screen was started in, whose pull requests
	// it lists; empty outside a repository.
	Repo string
	// Exec hands the terminal to a command; nil means tea.Exec.
	Exec func(tea.ExecCommand, tea.ExecCallback) tea.Cmd
}

// Run shows the screen until the user quits.
func Run(ctx context.Context, opts Options) error {
	program := tea.NewProgram(New(opts), tea.WithContext(ctx))
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("running the screen: %w", err)
	}

	return nil
}

// loading is what the screen shows as busy while the list is read.
const loading = "loading"

type mode int

const (
	modeList mode = iota
	modeConfirm
	modePulls
)

// Model is the state of the screen.
type Model struct {
	opts       Options
	mode       mode
	entries    []handoff.Entry
	cursor     int
	pulls      []handoff.PullRequest
	pullRepo   string
	pullCursor int
	confirm    confirmation
	busy       string
	status     string
	output     []string
	width      int
	height     int
}

// confirmation is an operation waiting for y.
type confirmation struct {
	prompt string
	run    func(Model) (Model, tea.Cmd)
}

// New returns the screen, loading the clones first.
func New(opts Options) Model {
	if opts.Exec == nil {
		opts.Exec = tea.Exec
	}

	return Model{
		opts: opts, mode: modeList, entries: nil, cursor: 0, pulls: nil, pullRepo: "", pullCursor: 0,
		confirm: confirmation{prompt: "", run: nil}, busy: loading, status: "", output: nil, width: 0, height: 0,
	}
}

// Init loads the clones.
func (m Model) Init() tea.Cmd {
	return m.listCmd()
}

// Update handles one message.
//
//nolint:ireturn // bubbletea requires tea.Model
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case listedMsg:
		m.busy = ""
		if msg.err != nil {
			m.status = "list failed: " + msg.err.Error()
		} else {
			m.entries = msg.entries
			m.cursor = max(0, min(m.cursor, len(m.entries)-1))
		}
	case finishedMsg:
		m.busy, m.status, m.output = "", result(msg.title, msg.err), msg.output
		m.busy = loading

		return m, m.listCmd()
	case pullsMsg:
		m.busy = ""
		if msg.err != nil {
			m.status = "pull requests failed: " + msg.err.Error()
		} else {
			m.mode, m.pulls, m.pullRepo, m.pullCursor = modePulls, msg.pulls, msg.repo, 0
		}
	case tea.KeyPressMsg:
		return m.key(msg.String())
	}

	return m, nil
}

func result(title string, err error) string {
	if err != nil {
		return title + ": " + err.Error()
	}

	return title + ": done"
}

func (m Model) key(key string) (Model, tea.Cmd) {
	if key == "ctrl+c" {
		return m, tea.Quit
	}

	switch m.mode {
	case modeConfirm:
		m.mode = modeList
		if key == "y" {
			return m.confirm.run(m)
		}

		m.status = "cancelled"

		return m, nil
	case modePulls:
		return m.pullKey(key)
	case modeList:
	}

	action, ok := listKeys[key]
	if !ok {
		return m, nil
	}

	if m.busy != "" && !action.whileBusy {
		m.status = "wait for " + m.busy

		return m, nil
	}

	return action.run(m)
}

func (m Model) selected() (handoff.Entry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.entries) {
		return handoff.Entry{}, false //nolint:exhaustruct // no entry
	}

	return m.entries[m.cursor], true
}
