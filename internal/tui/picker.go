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
	"path/filepath"
	"slices"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
)

// picker takes the screen to choose a row of something other than clones.
type picker struct {
	title  string
	header []string
	rows   [][]string
	cursor int
	done   func(m Model, picked int) (Model, tea.Cmd)
}

func (m Model) pickerKey(key string) (Model, tea.Cmd) {
	current := *m.picker

	switch key {
	case "j", "down":
		current.cursor = max(0, min(current.cursor+1, len(current.rows)-1))
	case "k", "up":
		current.cursor = max(current.cursor-1, 0)
	case "enter":
		m.picker = nil
		if len(current.rows) == 0 {
			return m, nil
		}

		return current.done(m, current.cursor)
	case keyEscape, "q":
		m.picker = nil

		return m, nil
	}

	m.picker = &current

	return m, nil
}

func (p picker) lines() []string {
	return table(slices.Concat([][]string{slices.Clone(p.header)}, p.rows), p.cursor+1)
}

type pullsMsg struct {
	repo  string
	pulls []handoff.PullRequest
	err   error
}

const pullLimit = 100

func (m Model) listPulls(repo string) (Model, tea.Cmd) {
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
		cursor: 0,
		done: func(model Model, picked int) (Model, tea.Cmd) {
			number := strconv.Itoa(msg.pulls[picked].Number)
			// Named here rather than by chelly so that the session can be started on it.
			name := filepath.Base(msg.repo) + "-pr-" + number
			model.menu = model.createMenu("create "+name, name, []string{"--pr", number, "--repo", msg.repo})

			return model, nil
		},
	}

	return m
}
