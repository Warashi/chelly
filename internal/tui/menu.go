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

// menu is a popup in the manner of Magit's transient: option keys cycle
// the values of the options, and action keys close it and run with them.
// The values are forgotten with the menu.
type menu struct {
	title   string
	options []option
	actions []menuAction
}

// option is a choice among values; the first is the default and "" means
// none, so the flag is left out.
type option struct {
	key    string
	flag   string
	values []string
	index  int
}

type menuAction struct {
	key   string
	label string
	// run gets the flags of the options that are set.
	run func(m Model, flags []string) (Model, tea.Cmd)
}

func (m Model) menuKey(key string) (Model, tea.Cmd) {
	current := *m.menu
	current.options = append([]option(nil), current.options...)

	for i, opt := range current.options {
		if opt.key == key {
			current.options[i].index = (opt.index + 1) % len(opt.values)
			m.menu = &current

			return m, nil
		}
	}

	for _, action := range current.actions {
		if action.key == key {
			m.menu = nil

			return action.run(m, current.flags())
		}
	}

	if key == keyEscape || key == "q" {
		m.menu = nil
	}

	return m, nil
}

func (c menu) flags() []string {
	var flags []string

	for _, opt := range c.options {
		if value := opt.values[opt.index]; value != "" {
			flags = append(flags, opt.flag, value)
		}
	}

	return flags
}

func (c menu) lines() []string {
	lines := []string{c.title}

	for _, opt := range c.options {
		values := make([]string, len(opt.values))
		for index, value := range opt.values {
			if value == "" {
				value = "(none)"
			}

			if index == opt.index {
				value = "[" + value + "]"
			}

			values[index] = value
		}

		lines = append(lines, "  "+opt.key+" "+opt.flag+"  "+strings.Join(values, " "))
	}

	actions := make([]string, 0, len(c.actions)+1)
	for _, action := range c.actions {
		actions = append(actions, action.key+" "+action.label)
	}

	return append(lines, "  "+strings.Join(append(actions, "esc close"), "  "))
}

// createMenu creates clones with createArgs and name, which is asked on
// the terminal when empty, and can start a session on them.
func (m Model) createMenu(title, name string, createArgs []string) *menu {
	create := func(andRun bool) func(Model, []string) (Model, tea.Cmd) {
		return func(model Model, flags []string) (Model, tea.Cmd) {
			return model, model.terminal(title, func(term *session) error {
				name := name
				if name == "" {
					if name = term.ask("name of the handoff:"); name == "" {
						return errDeclined
					}
				}

				err := term.chelly("", slices.Concat([]string{handoffCommand, "create"}, createArgs, []string{name})...)
				if err != nil || !andRun {
					return err
				}

				return term.chelly("", slices.Concat([]string{runCommand}, flags, []string{"--handoff", name})...)
			})
		}
	}

	return &menu{title: title, options: m.runOptions(), actions: []menuAction{
		{key: "c", label: "create", run: create(false)},
		{key: "r", label: "create and run", run: create(true)},
	}}
}

// runOptions choose the profile and the workspace of a session.
func (m Model) runOptions() []option {
	return []option{
		{key: "p", flag: "--profile", values: append([]string{""}, m.opts.Profiles...), index: 0},
		{key: "w", flag: "--workspace", values: append([]string{""}, m.opts.Workspaces...), index: 0},
	}
}
