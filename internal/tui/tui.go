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
	"slices"
	"strings"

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
	// GhqRoots hold the repositories a handoff can be created in.
	GhqRoots []string
	// Profiles and Workspaces are what a session can be started with,
	// besides the default profile and no workspace.
	Profiles   []string
	Workspaces []string
	// Exec hands the terminal to a command; nil means tea.Exec.
	Exec func(tea.ExecCommand, tea.ExecCallback) tea.Cmd
	// StartAgent starts one agent container for the chelly handoff commands
	// of the screen and returns the environment that has them use it; nil
	// leaves each command to start its own.
	StartAgent func() ([]string, error)
}

// Run shows the screen until the user quits.
func Run(ctx context.Context, opts Options) error {
	program := tea.NewProgram(New(opts), tea.WithContext(ctx))
	if _, err := program.Run(); err != nil {
		return fmt.Errorf("running the screen: %w", err)
	}

	return nil
}

type view int

const (
	viewNames view = iota
	viewClones
	viewRepos
)

// Model is the state of the screen. The selection is the key of a row, not
// its index, so that it stays on the same row when the list is read again.
type Model struct {
	opts     Options
	agentEnv []string
	entries  []handoff.Entry
	repos    []string
	// reposAsked is set once the repositories are being found.
	reposAsked bool
	marked     []string
	// filter narrows the rows; filtering means it takes the keys typed.
	filter    string
	filtering bool
	view      view
	selected  string
	menu      *menu
	picker    *picker
	status    string
	width     int
	height    int
}

// New returns the screen, loading the clones first.
func New(opts Options) Model {
	if opts.Exec == nil {
		opts.Exec = tea.Exec
	}

	return Model{
		opts: opts, agentEnv: nil, entries: nil, repos: nil, reposAsked: false, marked: nil, filter: "",
		filtering: false, view: viewNames, selected: "", menu: nil, picker: nil, status: "", width: 0, height: 0,
	}
}

// Init loads the clones, after starting the agent. The repositories are
// found when their view is first shown, so that the number of them does not
// slow the start.
func (m Model) Init() tea.Cmd {
	return m.agentCmd()
}

// Update handles one message.
//
//nolint:ireturn // bubbletea requires tea.Model
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case agentMsg:
		return m.agentStarted(msg)
	case listedMsg:
		return m.listed(msg)
	case finishedMsg:
		m.status = msg.status

		return m, m.listCmd()
	case reposMsg:
		m.repos = append([]string{}, msg.repos...)
	case pullsMsg:
		return m.pickPull(msg), nil
	case tea.KeyPressMsg:
		return m.keyPress(msg)
	}

	return m, nil
}

// agentStarted keeps what the handoff commands need to use the agent and
// lists the clones with it.
func (m Model) agentStarted(msg agentMsg) (Model, tea.Cmd) {
	m.agentEnv = msg.env
	if msg.err != nil {
		m.status = "shared agent failed, each operation starts its own: " + msg.err.Error()
	}

	return m, m.listCmd()
}

// listed shows the clones. A failure with the agent may be the agent gone,
// so the list is read again without it, and the operations start their own.
func (m Model) listed(msg listedMsg) (Model, tea.Cmd) {
	switch {
	case msg.err != nil && m.agentEnv != nil:
		m.agentEnv = nil
		m.status = "list failed with the shared agent, reading without it: " + msg.err.Error()

		return m, m.listCmd()
	case msg.err != nil:
		m.status = "list failed: " + msg.err.Error()
	default:
		m.entries = msg.entries
	}

	return m, nil
}

// keyPress gives the keys to the filter while it takes input.
func (m Model) keyPress(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	if m.filtering && m.menu == nil && m.picker == nil {
		return m.filterKey(msg)
	}

	return m.key(msg.String())
}

func (m Model) key(key string) (Model, tea.Cmd) {
	if key == "ctrl+c" {
		return m, tea.Quit
	}

	if m.menu != nil {
		return m.menuKey(key)
	}

	if m.picker != nil {
		return m.pickerKey(key)
	}

	if next, cmd, ok := m.screenKey(key); ok {
		return next, cmd
	}

	if move, ok := listKeys[key]; ok {
		return move(m), nil
	}

	keys := rowKeys
	if m.view == viewRepos {
		keys = repoKeys
	}

	if run, ok := keys[key]; ok {
		current, ok := m.current()
		if !ok {
			m.status = "no clone selected"

			return m, nil
		}

		// Until a move, the first row is selected without its key.
		m.selected = current.key

		return run(m, current)
	}

	return m, nil
}

// screenKey handles the keys that work on the screen, not on a row.
func (m Model) screenKey(key string) (Model, tea.Cmd, bool) {
	switch key {
	case "q":
		return m, tea.Quit, true
	case "tab":
		next, cmd := m.nextView()

		return next, cmd, true
	}

	next, ok := m.filterStart(key)

	return next, nil, ok
}

// row is one line of the list with what the operations need of it.
type row struct {
	key   string
	cells []string
	name  string
	// owners are the repositories holding the clones; empty when none is known.
	owners []string
	// target selects the clones of the row for chelly handoff.
	target []string
	// runDir and runArgs start a session on the clones.
	runDir  string
	runArgs []string
}

// rows returns the rows of the view: one per name, standing for its clones
// in every repository, or one per clone.
func (m Model) rows() []row {
	switch m.view {
	case viewClones:
		return m.filtered(m.cloneRows())
	case viewRepos:
		return m.filtered(m.repoRows())
	case viewNames:
	}

	return m.filtered(m.nameRows())
}

func (m Model) cloneRows() []row {
	rows := make([]row, 0, len(m.entries))

	for _, entry := range m.entries {
		current := row{
			key:   entry.Clone,
			cells: []string{entry.Repo, entry.Name, string(entry.State), short(entry.Head), entry.Branch},
			name:  entry.Name, owners: nil, target: nil, runDir: entry.Clone, runArgs: nil,
		}

		if entry.Owner != "" {
			current.owners = []string{entry.Owner}
			current.target = []string{"--repo", entry.Owner, entry.Name}
		}

		rows = append(rows, current)
	}

	return rows
}

func (m Model) nameRows() []row {
	var names []string

	for _, entry := range m.entries {
		if !slices.Contains(names, entry.Name) {
			names = append(names, entry.Name)
		}
	}

	slices.Sort(names)

	rows := make([]row, 0, len(names))

	for _, name := range names {
		var repos, states, owners []string

		for _, entry := range m.entries {
			if entry.Name != name {
				continue
			}

			repos = append(repos, entry.Repo)

			if !slices.Contains(states, string(entry.State)) {
				states = append(states, string(entry.State))
			}

			if entry.Owner != "" {
				owners = append(owners, entry.Owner)
			}
		}

		current := row{
			key: name, cells: []string{name, strings.Join(states, ","), strings.Join(repos, " ")},
			name: name, owners: owners, target: nil, runDir: "", runArgs: []string{"--handoff", name},
		}

		// The repositories shown, not --every-repo, which would look them
		// up again with an agent and could find others than those asked about.
		for _, owner := range owners {
			current.target = append(current.target, "--repo", owner)
		}

		if current.target != nil {
			current.target = append(current.target, name)
		}

		rows = append(rows, current)
	}

	return rows
}

func short(head string) string {
	return head[:min(len(head), shortHead)]
}

// cursor is the index of the selected row, or the first row when the
// selected one is gone.
func (m Model) cursor(rows []row) int {
	return max(0, slices.IndexFunc(rows, func(r row) bool { return r.key == m.selected }))
}

func (m Model) current() (row, bool) {
	rows := m.rows()
	if len(rows) == 0 {
		return row{}, false //nolint:exhaustruct // no row
	}

	return rows[m.cursor(rows)], true
}

func (m Model) move(delta int) Model {
	if rows := m.rows(); len(rows) > 0 {
		m.selected = rows[max(0, min(m.cursor(rows)+delta, len(rows)-1))].key
	}

	return m
}

// nextView switches the view and finds the repositories the first time
// their view is shown.
func (m Model) nextView() (Model, tea.Cmd) {
	m = m.switchView()
	if m.view != viewRepos || m.reposAsked {
		return m, nil
	}

	m.reposAsked = true

	return m, m.reposCmd()
}

// switchView goes from names to clones, keeping the selection on the
// name, then to the repositories, starting at the one the screen started
// in, and back to the names.
func (m Model) switchView() Model {
	current, _ := m.current()
	m.view = (m.view + 1) % (viewRepos + 1)

	switch m.view {
	case viewClones:
		for _, r := range m.rows() {
			if r.name == current.name {
				m.selected = r.key

				break
			}
		}
	case viewRepos:
		m.selected = m.opts.Repo
	case viewNames:
		m.selected = ""
	}

	return m
}
