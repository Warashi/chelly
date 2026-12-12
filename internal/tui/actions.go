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
	"errors"
	"os/exec"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// listKeys need no selected row.
var listKeys = map[string]func(Model) (Model, tea.Cmd){
	"j":    moveBy(1),
	"down": moveBy(1),
	"k":    moveBy(-1),
	"up":   moveBy(-1),
	//nolint:unparam // the signature of every list key
	"tab": func(m Model) (Model, tea.Cmd) { return m.switchView(), nil },
	"c":   Model.pickRepositories,
	"p":   Model.listPulls,
}

func moveBy(delta int) func(Model) (Model, tea.Cmd) {
	return func(m Model) (Model, tea.Cmd) { return m.move(delta), nil }
}

// rowKeys work on the clones of the selected row. Whether an operation
// applies to their state is not checked here: chelly refuses what does
// not apply, and its message stays on the terminal.
var rowKeys = map[string]func(Model, row) (Model, tea.Cmd){
	"f": handoffOp("fetch", func(selected row) script {
		return regardless(run("fetch", selected), logThenTake(selected))
	}),
	"l": handoffOp("log", logThenTake),
	"t": handoffOp("take", take),
	"u": handoffOp("update", func(selected row) script { return run("update", selected) }),
	"s": handoffOp("send", func(selected row) script { return run("send", selected) }),
	"x": handoffOp("remove", remove),
	//nolint:unparam // the signature of every row key
	"r": func(model Model, selected row) (Model, tea.Cmd) {
		model.menu = &menu{title: runCommand + " " + selected.name, options: model.runOptions(), actions: []menuAction{{
			key: "r", label: runCommand,
			run: func(m Model, flags []string) (Model, tea.Cmd) {
				return m, m.terminal(runCommand+" "+selected.name, func(term *session) error {
					return term.chelly(selected.runDir, slices.Concat([]string{runCommand}, flags, selected.runArgs)...)
				})
			},
		}}}

		return model, nil
	},
}

const (
	handoffCommand = "handoff"
	runCommand     = "run"
)

const help = "f fetch  l log  t take  u update  s send  x remove  r run  c create  p pull requests  " +
	"tab names/clones  q quit"

func handoffOp(verb string, operation func(row) script) func(Model, row) (Model, tea.Cmd) {
	return func(model Model, selected row) (Model, tea.Cmd) {
		if selected.target == nil {
			model.status = "no repository records " + selected.name

			return model, nil
		}

		return model, model.terminal(verb+" "+selected.name, operation(selected))
	}
}

func run(verb string, selected row) script {
	return func(term *session) error {
		return term.chelly("", append([]string{handoffCommand, verb}, selected.target...)...)
	}
}

// regardless runs next even when first fails: fetch and log fail for one
// clone without commits among the clones of a name, while take of the
// others still applies, and take refuses what does not.
func regardless(first, next script) script {
	return func(term *session) error {
		return errors.Join(first(term), next(term))
	}
}

// logThenTake shows the fetched commits with their patches and offers to
// take them. log flags go before the name; the rest belongs to git log.
func logThenTake(selected row) script {
	return regardless(func(term *session) error {
		return term.chelly("", append(append([]string{handoffCommand, "log"}, selected.target...), "-p")...)
	}, take(selected))
}

func take(selected row) script {
	onto := make([]string, 0, len(selected.owners))
	for _, owner := range selected.owners {
		onto = append(onto, currentBranch(owner)+" of "+owner)
	}

	return ask("take "+selected.name+" onto "+strings.Join(onto, ", "),
		"including commits that failed the check", "take", selected)
}

func remove(selected row) script {
	return ask("remove "+selected.name+" from "+strings.Join(selected.owners, ", "),
		"discarding uncollected work", "remove", selected)
}

// ask runs the operation on y, and with --force on f.
func ask(question, force, verb string, selected row) script {
	return func(term *session) error {
		args := append([]string{handoffCommand, verb}, selected.target...)

		switch term.ask(question + "? [y/N, f: --force, " + force + "]") {
		case "y":
		case "f":
			args = append(args, "--force")
		default:
			return errDeclined
		}

		return term.chelly("", args...)
	}
}

// currentBranch names what take would commit onto.
func currentBranch(dir string) string {
	out, err := exec.CommandContext(context.Background(), "git", "-C", dir, //nolint:gosec // the owner's repository
		"symbolic-ref", "--quiet", "--short", "HEAD").Output()
	if err != nil {
		return "a detached HEAD"
	}

	return strings.TrimSpace(string(out))
}
