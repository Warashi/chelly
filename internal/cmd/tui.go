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
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/tui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var errNoTerminal = errors.New("tui needs a terminal on stdin and stdout")

// startRepo returns the repository the screen starts in, or "" outside one.
func startRepo(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

// ghqRoots returns the ghq roots handoff create accepts repositories under.
func ghqRoots(ctx context.Context) []string {
	out, err := exec.CommandContext(ctx, "git", "config", "--path", "--get-all", "ghq.root").Output()
	if err != nil {
		return nil
	}

	return strings.Fields(string(out))
}

func newTUICommand() *cobra.Command {
	return &cobra.Command{
		Use:          "tui",
		Short:        "Show the handoff clones and run operations on them in a full-screen view",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, _ []string) error {
			if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
				return errNoTerminal
			}

			self, err := os.Executable()
			if err != nil {
				return fmt.Errorf("finding the chelly executable: %w", err)
			}

			cfg, err := config.LoadConfig()
			if err != nil {
				return fmt.Errorf("loading config: %w", err)
			}

			// The default profile is what a session starts with when none is chosen.
			profiles := slices.DeleteFunc(slices.Sorted(maps.Keys(cfg.Profiles)), func(name string) bool {
				return name == config.DefaultProfile
			})

			agent := &screenAgent{mu: sync.Mutex{}, agent: nil}
			defer agent.Close()

			return tui.Run(cobraCmd.Context(), tui.Options{
				Self: self, GH: ghProgram, Repo: startRepo(cobraCmd.Context()), GhqRoots: ghqRoots(cobraCmd.Context()),
				Profiles: profiles, Workspaces: slices.Sorted(maps.Keys(cfg.Workspaces)), Exec: nil,
				StartAgent: func() ([]string, error) { return agent.start(cobraCmd.Context(), cfg) },
			})
		},
	}
}
