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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
)

type listedMsg struct {
	entries []handoff.Entry
	err     error
}

type finishedMsg struct {
	title  string
	output []string
	err    error
}

type pullsMsg struct {
	repo  string
	pulls []handoff.PullRequest
	err   error
}

// listCmd reads handoff list --all --json. Only stdout is parsed, because
// pre_run commands of the handoff profile write to stderr.
func (m Model) listCmd() tea.Cmd {
	self := m.opts.Self

	return func() tea.Msg {
		cmd := exec.CommandContext(context.Background(), self, "handoff", "list", "--all", "--json")

		var stdout, stderr bytes.Buffer

		cmd.Stdout, cmd.Stderr = &stdout, &stderr

		if err := cmd.Run(); err != nil {
			return listedMsg{entries: nil, err: fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))}
		}

		var entries []handoff.Entry
		if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
			return listedMsg{entries: nil, err: fmt.Errorf("parsing the list: %w", err)}
		}

		return listedMsg{entries: entries, err: nil}
	}
}

// background runs chelly in dir without a terminal and shows its output
// afterwards. stdin stays empty: a terminal there would make the container
// runtime attach it.
func (m Model) background(title, dir string, args ...string) (Model, tea.Cmd) {
	m.busy = title
	self := m.opts.Self

	return m, func() tea.Msg {
		cmd := exec.CommandContext(context.Background(), self, args...) //nolint:gosec // chelly itself
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()

		return finishedMsg{title: title, output: strings.Split(strings.TrimRight(string(out), "\n"), "\n"), err: err}
	}
}

type pause int

const (
	pauseOnFailure pause = iota
	pauseAlways
)

// terminal hands the terminal to chelly in dir. Its output is gone once the
// screen returns, so it waits for Enter first: always, or after a failure.
func (m Model) terminal(title, dir string, when pause, args ...string) tea.Cmd {
	cmd := exec.CommandContext(context.Background(), m.opts.Self, args...) //nolint:gosec // chelly itself
	cmd.Dir = dir

	return m.opts.Exec(&terminalCommand{cmd: cmd, when: when, in: nil, out: io.Discard}, func(err error) tea.Msg {
		return finishedMsg{title: title, output: nil, err: err}
	})
}

type terminalCommand struct {
	cmd  *exec.Cmd
	when pause
	in   io.Reader
	out  io.Writer
}

func (c *terminalCommand) SetStdin(r io.Reader)  { c.cmd.Stdin, c.in = r, r }
func (c *terminalCommand) SetStdout(w io.Writer) { c.cmd.Stdout, c.out = w, w }
func (c *terminalCommand) SetStderr(w io.Writer) { c.cmd.Stderr = w }

func (c *terminalCommand) Run() error {
	err := c.cmd.Run()
	if c.when == pauseOnFailure && err == nil || c.in == nil {
		return err //nolint:wrapcheck // reported as the command's result
	}

	state := "done"
	if err != nil {
		state = err.Error()
	}

	_, _ = fmt.Fprintf(c.out, "\n[%s] press Enter to return ", state)
	_, _ = bufio.NewReader(c.in).ReadString('\n')

	return err //nolint:wrapcheck // reported as the command's result
}
