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
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
)

// picker takes the screen to choose rows of something other than clones:
// one with enter, or with marks, the marked ones.
type picker struct {
	title  string
	header []string
	rows   [][]string
	cursor int
	// marked is nil when one row is chosen.
	marked []bool
	done   func(m Model, picked []int) (Model, tea.Cmd)
}

func (m Model) pickerKey(key string) (Model, tea.Cmd) {
	current := *m.picker
	current.marked = slices.Clone(current.marked)

	switch key {
	case "j", "down":
		current.cursor = max(0, min(current.cursor+1, len(current.rows)-1))
	case "k", "up":
		current.cursor = max(current.cursor-1, 0)
	case "space":
		if current.marked != nil {
			current.marked[current.cursor] = !current.marked[current.cursor]
		}
	case "enter":
		m.picker = nil

		return current.done(m, current.picked())
	case "esc", "q":
		m.picker = nil

		return m, nil
	}

	m.picker = &current

	return m, nil
}

func (p picker) picked() []int {
	var picked []int

	for i, marked := range p.marked {
		if marked {
			picked = append(picked, i)
		}
	}

	if len(picked) == 0 && len(p.rows) > 0 {
		picked = []int{p.cursor}
	}

	return picked
}

// lines are the header and the rows of the picker, with the marks.
func (p picker) lines() []string {
	rows := append(make([][]string, 0, 1+len(p.rows)), slices.Clone(p.header))

	for index, cells := range p.rows {
		cells = slices.Clone(cells)

		switch {
		case p.marked == nil:
		case p.marked[index]:
			cells[0] = "* " + cells[0]
		default:
			cells[0] = "  " + cells[0]
		}

		rows = append(rows, cells)
	}

	return table(rows, p.cursor+1)
}

// pickRepositories creates clones of one name in the marked repositories
// under the ghq roots, starting with the one the screen started in.
func (m Model) pickRepositories() (Model, tea.Cmd) {
	repos := repositories(m.opts.GhqRoots)
	if len(repos) == 0 {
		m.status = "no repository under the ghq roots"

		return m, nil
	}

	rows, marked := make([][]string, len(repos)), make([]bool, len(repos))
	for i, repo := range repos {
		rows[i], marked[i] = []string{repo}, repo == m.opts.Repo
	}

	m.picker = &picker{
		title: "create a handoff in the marked repositories", header: []string{"REPOSITORY"}, rows: rows, cursor: 0,
		marked: marked,
		done: func(model Model, picked []int) (Model, tea.Cmd) {
			args := make([]string, 0, 2*len(picked)) //nolint:mnd // --repo and the repository
			for _, i := range picked {
				args = append(args, "--repo", repos[i])
			}

			model.menu = model.createMenu("create in "+strconv.Itoa(len(picked))+" repositories", "", args)

			return model, nil
		},
	}

	return m, nil
}

// repositories finds the Git repositories under the roots, without looking
// inside them.
func repositories(roots []string) []string {
	var repos []string

	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || !entry.IsDir() {
				return nil //nolint:nilerr // an unreadable directory holds no repository to offer
			}

			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
				repos = append(repos, path)

				return filepath.SkipDir
			}

			return nil
		})
	}

	slices.Sort(repos)

	return repos
}

type pullsMsg struct {
	repo  string
	pulls []handoff.PullRequest
	err   error
}

const pullLimit = 100

// listPulls lists the pull requests of the repository the screen started
// in, or else of the selected row's repository.
func (m Model) listPulls() (Model, tea.Cmd) {
	repo := m.opts.Repo
	if current, ok := m.current(); repo == "" && ok && len(current.owners) > 0 {
		repo = current.owners[0]
	}

	if repo == "" {
		m.status = "start in a repository or select a clone to list pull requests"

		return m, nil
	}

	gh := m.opts.GH

	return m, func() tea.Msg {
		pulls, err := handoff.ListPullRequests(context.Background(), repo, gh, pullLimit)

		return pullsMsg{repo: repo, pulls: pulls, err: err}
	}
}

func (m Model) pickPull(msg pullsMsg) Model {
	if msg.err != nil {
		m.status = "pull requests failed: " + msg.err.Error()

		return m
	}

	rows := make([][]string, 0, len(msg.pulls))

	for _, pull := range msg.pulls {
		draft := ""
		if pull.IsDraft {
			draft = "draft"
		}

		rows = append(rows, []string{"#" + strconv.Itoa(pull.Number), pull.Title, pull.Author.Login, pull.Branch, draft})
	}

	m.picker = &picker{
		title: "pull requests of " + msg.repo, header: []string{"#", "TITLE", "AUTHOR", "BRANCH", ""}, rows: rows,
		cursor: 0, marked: nil,
		done: func(model Model, picked []int) (Model, tea.Cmd) {
			if len(picked) == 0 {
				return model, nil
			}

			number := strconv.Itoa(msg.pulls[picked[0]].Number)
			// Named here rather than by chelly so that the session can be started on it.
			name := filepath.Base(msg.repo) + "-pr-" + number
			model.menu = model.createMenu("create "+name, name, []string{"--pr", number, "--repo", msg.repo})

			return model, nil
		},
	}

	return m
}
