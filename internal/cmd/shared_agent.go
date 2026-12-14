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

package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/spf13/cobra"
)

// sharedAgentEnv names a running container that chelly handoff commands run
// their scripts in, instead of checking the image, running the pre_run
// commands, and starting a container each.
const sharedAgentEnv = "CHELLY_HANDOFF_AGENT_CONTAINER"

var errSharedAgentExited = errors.New("the shared agent container exited")

const (
	sharedAgentPoll   = 100 * time.Millisecond
	sharedAgentWait   = time.Minute
	sharedAgentSuffix = 6
)

// sharedAgent is a container kept running for handoff scripts. It runs cat
// on a pipe from chelly, so it ends once chelly closes the pipe or exits,
// however it exits, and --rm then removes it.
type sharedAgent struct {
	name  string
	stdin io.Closer
}

// startSharedAgent starts the container the way the agent of every handoff
// command would and returns once scripts can run in it. The output of the
// pre_run commands and of the runtime goes into the error, not to a
// terminal that may be showing a screen.
func startSharedAgent(ctx context.Context, cfg config.Config) (*sharedAgent, error) {
	var logs bytes.Buffer

	agent, err := newContainerAgent(ctx, cfg, &logs)
	if err != nil {
		return nil, withLogs(err, &logs)
	}

	if agent.shared != "" {
		return &sharedAgent{name: agent.shared, stdin: nil}, nil
	}

	suffix := make([]byte, sharedAgentSuffix)
	_, _ = rand.Read(suffix)
	name := "chelly-handoff-" + hex.EncodeToString(suffix)
	agent.extraArgs = append(slices.Clone(agent.extraArgs), "--name", name)

	// Not bound to ctx: the pipe, not a signal, ends the container.
	//nolint:gosec // configured runtime
	cmd := exec.CommandContext(context.WithoutCancel(ctx), cfg.ContainerCmd, agent.runArgs([]string{"cat"})...)
	cmd.Dir = cfg.HandoffRoot
	cmd.Env = withoutOwnerOnly(os.Environ(), func(entry string) string {
		name, _, _ := strings.Cut(entry, "=")

		return name
	})
	cmd.Stdout, cmd.Stderr = io.Discard, &logs
	// Its own process group keeps the Ctrl+C typed during an operation, which
	// goes to the whole foreground group, from ending the container.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} //nolint:exhaustruct // the fields differ by platform

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("connecting the shared agent: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting the shared agent: %w", err)
	}

	done := make(chan struct{})

	go func() {
		_ = cmd.Wait()

		close(done)
	}()

	shared := &sharedAgent{name: name, stdin: stdin}

	if err := shared.waitRunning(ctx, cfg, done); err != nil {
		shared.Close()

		if errors.Is(err, errSharedAgentExited) {
			return nil, withLogs(err, &logs)
		}

		return nil, err
	}

	return shared, nil
}

// Env is what a handoff command needs to run its scripts in the container.
func (s *sharedAgent) Env() []string {
	return []string{sharedAgentEnv + "=" + s.name}
}

// Close lets the container end without waiting for it.
func (s *sharedAgent) Close() {
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
}

// waitRunning waits until a command runs in the container: the runtime
// returns from starting it before exec works.
func (s *sharedAgent) waitRunning(ctx context.Context, cfg config.Config, done <-chan struct{}) error {
	ctx, cancel := context.WithTimeout(ctx, sharedAgentWait)
	defer cancel()

	for {
		args := container.ExecArgs(s.name, cfg.HandoffRoot, []string{"true"})

		out, err := exec.CommandContext(ctx, cfg.ContainerCmd, args...).CombinedOutput() //nolint:gosec // configured runtime
		if err == nil {
			return nil
		}

		select {
		case <-done:
			return errSharedAgentExited
		case <-ctx.Done():
			return fmt.Errorf("waiting for the shared agent: %w: exec: %s", ctx.Err(), strings.TrimSpace(string(out)))
		case <-time.After(sharedAgentPoll):
		}
	}
}

// screenAgent holds the shared agent of a screen, started on demand, until
// Close; chelly exiting ends it as well.
type screenAgent struct {
	mu    sync.Mutex
	agent *sharedAgent
}

// Close ends the shared agent, if one was started.
func (s *screenAgent) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.agent != nil {
		s.agent.Close()
	}
}

func (s *screenAgent) start(ctx context.Context, cfg config.Config) ([]string, error) {
	agent, err := startSharedAgent(ctx, cfg)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.agent = agent

	return agent.Env(), nil
}

func newHandoffAgentCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "agent",
		Short: "Start one agent container for other handoff commands and keep it until stdin closes",
		Long: `Start the agent container the handoff commands would each start, print the
environment that has them use it, and keep it until stdin closes.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, _ []string) error {
			cfg, err := config.LoadConfig()
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}

			// A Ctrl+C typed during an operation goes to the whole foreground
			// process group; the agent ends with stdin instead.
			signal.Ignore(os.Interrupt)

			agent, err := startSharedAgent(cobraCmd.Context(), cfg)
			if err != nil {
				return err
			}

			defer agent.Close()

			if _, err := fmt.Fprintln(cobraCmd.OutOrStdout(), strings.Join(agent.Env(), "\n")); err != nil {
				return fmt.Errorf("writing the environment: %w", err)
			}

			_, _ = io.Copy(io.Discard, cobraCmd.InOrStdin())

			return nil
		},
	}
}

func withLogs(err error, logs *bytes.Buffer) error {
	if text := strings.TrimSpace(logs.String()); text != "" {
		return fmt.Errorf("%w: %s", err, text)
	}

	return err
}
