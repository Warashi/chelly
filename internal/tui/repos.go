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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type reposMsg struct {
	repos []string
}

// reposCmd finds the repositories under the ghq roots once: walking them
// on every redraw would be slow.
func (m Model) reposCmd() tea.Cmd {
	roots := m.opts.GhqRoots

	return func() tea.Msg {
		return reposMsg{repos: repositories(roots)}
	}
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

func (m Model) repoRows() []row {
	rows := make([]row, 0, len(m.repos))

	for _, repo := range m.repos {
		var names []string

		for _, entry := range m.entries {
			if entry.Owner == repo {
				names = append(names, entry.Name)
			}
		}

		mark := "  "
		if slices.Contains(m.marked, repo) {
			mark = "* "
		}

		rows = append(rows, row{
			key: repo, cells: []string{mark + repo, strings.Join(names, " ")},
			name: "", owners: []string{repo}, target: nil, runDir: "", runArgs: nil,
		})
	}

	return rows
}

// repoKeys start handoffs from repositories.
var repoKeys = map[string]func(Model, row) (Model, tea.Cmd){
	"space": func(model Model, selected row) (Model, tea.Cmd) { //nolint:unparam // the signature of every row key
		if slices.Contains(model.marked, selected.key) {
			model.marked = slices.DeleteFunc(slices.Clone(model.marked), func(repo string) bool { return repo == selected.key })
		} else {
			model.marked = append(slices.Clone(model.marked), selected.key)
		}

		return model.move(1), nil
	},
	"c": createInMarked,
	"p": func(m Model, selected row) (Model, tea.Cmd) { return m.listPulls(selected.key) },
}

// createInMarked creates one name in the marked repositories, or else in
// the selected one. The marks go into the menu.
func createInMarked(model Model, selected row) (Model, tea.Cmd) { //nolint:unparam // the signature of every row key
	repos := model.marked
	if len(repos) == 0 {
		repos = []string{selected.key}
	}

	args := make([]string, 0, 2*len(repos)) //nolint:mnd // --repo and the repository
	for _, repo := range model.repos {
		if slices.Contains(repos, repo) {
			args = append(args, "--repo", repo)
		}
	}

	model.marked = nil
	model.menu = model.createMenu("create in "+strconv.Itoa(len(repos))+" repositories", "", args)

	return model, nil
}
