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
	"errors"
	"fmt"
	"io"
	"os"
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
	status string
}

type agentMsg struct {
	env []string
	err error
}

// agentCmd starts the agent before the first list, which would otherwise
// start one of its own.
func (m Model) agentCmd() tea.Cmd {
	start := m.opts.StartAgent

	return func() tea.Msg {
		if start == nil {
			return agentMsg{env: nil, err: nil}
		}

		env, err := start()

		return agentMsg{env: env, err: err}
	}
}

// listCmd reads handoff list --all --json. Only stdout is parsed, because
// pre_run commands of the handoff profile write to stderr.
func (m Model) listCmd() tea.Cmd {
	self, env := m.opts.Self, m.agentEnv

	return func() tea.Msg {
		cmd := exec.CommandContext(context.Background(), self, "handoff", "list", "--all", "--json")

		cmd.Env = append(os.Environ(), env...)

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

// errDeclined ends a script whose question was not answered yes.
var errDeclined = errors.New("cancelled")

// script is an operation on the terminal: chelly commands and the questions
// between them, so that a sequence needs no state on the screen.
type script func(*session) error

// session is the terminal a script runs on.
type session struct {
	self string
	// agentEnv goes to the chelly handoff commands only: a session started
	// with chelly run must not see the agent.
	agentEnv []string
	in       io.Reader
	line     *bufio.Reader
	out      io.Writer
	err      io.Writer
}

// chelly runs chelly in dir, or where the screen started when dir is empty.
func (s *session) chelly(dir string, args ...string) error {
	_, _ = fmt.Fprintf(s.out, "$ chelly %s\n", strings.Join(args, " "))

	cmd := exec.CommandContext(context.Background(), s.self, args...) //nolint:gosec // chelly itself
	cmd.Dir, cmd.Stdout, cmd.Stderr = dir, s.out, s.err

	if len(args) > 0 && args[0] == handoffCommand {
		cmd.Env = append(os.Environ(), s.agentEnv...)
	}

	// Any other reader would be copied into a pipe in the background,
	// taking the answers to the questions that follow.
	if file, ok := s.in.(*os.File); ok {
		cmd.Stdin = file
	}

	return cmd.Run() //nolint:wrapcheck // shown as the result of the script
}

// ask prints a question and returns the answer.
func (s *session) ask(question string) string {
	_, _ = fmt.Fprint(s.out, question+" ")
	answer, _ := s.line.ReadString('\n')

	return strings.TrimSpace(answer)
}

// terminal hands the terminal to a script and reports how it ended. Output
// is gone once the screen returns, so it waits for Enter unless the script
// was declined, which the user has just seen.
func (m Model) terminal(title string, run script) tea.Cmd {
	command := &terminalCommand{
		self: m.opts.Self, agentEnv: m.agentEnv, run: run, in: nil, out: io.Discard, err: io.Discard,
	}

	return m.opts.Exec(command, func(err error) tea.Msg {
		switch {
		case errors.Is(err, errDeclined):
			return finishedMsg{status: title + ": cancelled"}
		case err != nil:
			return finishedMsg{status: title + ": " + err.Error()}
		default:
			return finishedMsg{status: title + ": done"}
		}
	})
}

type terminalCommand struct {
	self     string
	agentEnv []string
	run      script
	in       io.Reader
	out      io.Writer
	err      io.Writer
}

func (c *terminalCommand) SetStdin(r io.Reader)  { c.in = r }
func (c *terminalCommand) SetStdout(w io.Writer) { c.out = w }
func (c *terminalCommand) SetStderr(w io.Writer) { c.err = w }

func (c *terminalCommand) Run() error {
	terminal := &session{self: c.self, agentEnv: c.agentEnv, in: c.in, line: bufio.NewReader(c.in), out: c.out, err: c.err}

	err := c.run(terminal)
	if errors.Is(err, errDeclined) {
		return err
	}

	state := "done"
	if err != nil {
		state = err.Error()
	}

	terminal.ask("\n[" + state + "] press Enter to return")

	return err
}
