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
	"os/exec"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
)

// action is what a key does on the list.
type action struct {
	help      string
	whileBusy bool
	run       func(Model) (Model, tea.Cmd)
}

const pullLimit = 100

// listKeys maps keys to actions. The state of a clone is not checked here:
// chelly refuses what does not apply, and its message is shown.
var listKeys = map[string]action{
	"q":    {help: "quit", whileBusy: true, run: func(m Model) (Model, tea.Cmd) { return m, tea.Quit }},
	"j":    {help: "", whileBusy: true, run: func(m Model) (Model, tea.Cmd) { return m.move(1), nil }},
	"down": {help: "", whileBusy: true, run: func(m Model) (Model, tea.Cmd) { return m.move(1), nil }},
	"k":    {help: "", whileBusy: true, run: func(m Model) (Model, tea.Cmd) { return m.move(-1), nil }},
	"up":   {help: "", whileBusy: true, run: func(m Model) (Model, tea.Cmd) { return m.move(-1), nil }},
	"g":    {help: "reload", whileBusy: false, run: Model.reload},
	"f":    {help: "fetch", whileBusy: false, run: ownerOp("fetch")},
	"u":    {help: "update", whileBusy: false, run: ownerOp("update")},
	"s":    {help: "send", whileBusy: false, run: ownerOp("send")},
	"l":    {help: "log -p", whileBusy: false, run: Model.log},
	"t":    {help: "take", whileBusy: false, run: takeOp(false)},
	"T":    {help: "take --force", whileBusy: false, run: takeOp(true)},
	"x":    {help: "remove", whileBusy: false, run: removeOp(false)},
	"X":    {help: "remove --force", whileBusy: false, run: removeOp(true)},
	"r":    {help: "run in clone", whileBusy: false, run: Model.runClone},
	"R":    {help: "run --handoff", whileBusy: false, run: Model.runSession},
	"p":    {help: "pull requests", whileBusy: false, run: Model.listPulls},
}

// helpOrder is the order the list help shows the keys in.
var helpOrder = []string{"f", "l", "t", "T", "u", "s", "x", "X", "r", "R", "p", "g", "q"}

func (m Model) move(delta int) Model {
	m.cursor = max(0, min(m.cursor+delta, len(m.entries)-1))

	return m
}

func (m Model) reload() (Model, tea.Cmd) {
	m.busy = loading

	return m, m.listCmd()
}

// withOwner runs op on the selected clone when its repository is known.
func withOwner(operation func(Model, handoff.Entry) (Model, tea.Cmd)) func(Model) (Model, tea.Cmd) {
	return func(model Model) (Model, tea.Cmd) {
		entry, ok := model.selected()
		if !ok || entry.Owner == "" {
			model.status = "no repository records this clone"

			return model, nil
		}

		return operation(model, entry)
	}
}

func ownerOp(verb string) func(Model) (Model, tea.Cmd) {
	return withOwner(func(m Model, entry handoff.Entry) (Model, tea.Cmd) {
		return m.background(verb+" "+entry.Name, entry.Owner, "handoff", verb, entry.Name)
	})
}

func (m Model) log() (Model, tea.Cmd) {
	return withOwner(func(m Model, entry handoff.Entry) (Model, tea.Cmd) {
		// A pager that exits on a short log would return at once, so it always waits.
		return m, m.terminal("log "+entry.Name, entry.Owner, pauseAlways, "handoff", "log", entry.Name, "-p")
	})(m)
}

func takeOp(force bool) func(Model) (Model, tea.Cmd) {
	return withOwner(func(model Model, entry handoff.Entry) (Model, tea.Cmd) {
		args := []string{"handoff", "take", entry.Name}
		prompt := "take " + entry.Name + " onto " + currentBranch(entry.Owner) + " of " + entry.Owner

		if force {
			args = append(args, "--force")
			prompt += ", including commits that failed the check"
		}

		return model.ask(prompt, func(m Model) (Model, tea.Cmd) {
			return m, m.terminal("take "+entry.Name, entry.Owner, pauseAlways, args...)
		})
	})
}

func removeOp(force bool) func(Model) (Model, tea.Cmd) {
	return withOwner(func(model Model, entry handoff.Entry) (Model, tea.Cmd) {
		args := []string{"handoff", "remove", entry.Name}
		prompt := "remove " + entry.Name + " of " + entry.Repo

		if force {
			args = append(args, "--force")
			prompt += ", discarding uncollected work"
		}

		return model.ask(prompt, func(m Model) (Model, tea.Cmd) {
			return m.background("remove "+entry.Name, entry.Owner, args...)
		})
	})
}

func (m Model) ask(prompt string, run func(Model) (Model, tea.Cmd)) (Model, tea.Cmd) {
	m.mode, m.confirm = modeConfirm, confirmation{prompt: prompt + "? [y/N]", run: run}

	return m, nil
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

func (m Model) runClone() (Model, tea.Cmd) {
	entry, ok := m.selected()
	if !ok || entry.Clone == "" {
		m.status = "no clone selected"

		return m, nil
	}

	return m, m.terminal("run in "+entry.Name, entry.Clone, pauseOnFailure, "run")
}

func (m Model) runSession() (Model, tea.Cmd) {
	entry, ok := m.selected()
	if !ok {
		m.status = "no clone selected"

		return m, nil
	}

	return m, m.terminal("run --handoff "+entry.Name, "", pauseOnFailure, "run", "--handoff", entry.Name)
}

// listPulls lists the pull requests of the repository the screen started
// in, or else of the selected clone's repository.
func (m Model) listPulls() (Model, tea.Cmd) {
	repo := m.opts.Repo
	if entry, ok := m.selected(); repo == "" && ok {
		repo = entry.Owner
	}

	if repo == "" {
		m.status = "start in a repository or select a clone to list pull requests"

		return m, nil
	}

	m.busy = "pull requests"
	gh := m.opts.GH

	return m, func() tea.Msg {
		pulls, err := handoff.ListPullRequests(context.Background(), repo, gh, pullLimit)

		return pullsMsg{repo: repo, pulls: pulls, err: err}
	}
}

func (m Model) pullKey(key string) (Model, tea.Cmd) {
	switch key {
	case "j", "down":
		m.pullCursor = max(0, min(m.pullCursor+1, len(m.pulls)-1))
	case "k", "up":
		m.pullCursor = max(0, m.pullCursor-1)
	case "esc", "q":
		m.mode = modeList
	case "enter":
		if m.pullCursor >= len(m.pulls) || m.busy != "" {
			return m, nil
		}

		m.mode = modeList
		number := strconv.Itoa(m.pulls[m.pullCursor].Number)

		return m.background("create --pr "+number, m.pullRepo, "handoff", "create", "--pr", number)
	}

	return m, nil
}
