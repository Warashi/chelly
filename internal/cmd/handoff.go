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
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/handoff"
	"github.com/spf13/cobra"
)

func newHandoffCommand() *cobra.Command {
	handoffCmd := &cobra.Command{
		Use:   "handoff",
		Short: "Move Git history between your repository and isolated agent clones",
	}

	handoffCmd.AddCommand(
		newHandoffCreateCommand(),
		newHandoffFetchCommand(),
		newHandoffUpdateCommand(),
		newHandoffSendCommand(),
		newHandoffRemoveCommand(),
		newHandoffWhereCommand(),
		newHandoffIDCommand(),
		newHandoffNameCommand(),
	)

	return handoffCmd
}

func newHandoffCreateCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "create [NAME [COMMIT]]",
		Short:        "Clone HEAD, or COMMIT without moving HEAD, into a new agent workspace",
		Args:         cobra.MaximumNArgs(2), //nolint:mnd // NAME and COMMIT
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, true)
			if err != nil {
				return err
			}

			args = append(args, "", "")

			return handoffs.Create(cobraCmd.Context(), args[0], args[1])
		},
	}
}

func newHandoffFetchCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "fetch [NAME]",
		Short:        "Collect the agent's commits and check the paths they add",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, true)
			if err != nil {
				return err
			}

			return handoffs.Fetch(cobraCmd.Context(), firstArg(args))
		},
	}
}

func newHandoffUpdateCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "update [NAME]",
		Short:        "Reset the agent workspace to the tip of your branch",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, true)
			if err != nil {
				return err
			}

			return handoffs.Update(cobraCmd.Context(), firstArg(args))
		},
	}
}

func newHandoffSendCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "send [NAME [REF...]]",
		Short:        "Deliver your branches to upstream/<branch> in the agent workspace",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, true)
			if err != nil {
				return err
			}

			var refs []string
			if len(args) > 1 {
				refs = args[1:]
			}

			return handoffs.Send(cobraCmd.Context(), firstArg(args), refs)
		},
	}
}

func newHandoffRemoveCommand() *cobra.Command {
	var force bool

	removeCmd := &cobra.Command{
		Use:          "remove [NAME]",
		Short:        "Delete the agent workspace and its remote",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, true)
			if err != nil {
				return err
			}

			return handoffs.Remove(cobraCmd.Context(), firstArg(args), force)
		},
	}

	removeCmd.Flags().BoolVar(&force, "force", false, "discard uncollected commits and uncommitted changes")

	return removeCmd
}

func newHandoffWhereCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "where",
		Short:        "Print the directory holding this repository's agent workspaces",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, _ []string) error {
			handoffs, err := newHandoffs(cobraCmd, false)
			if err != nil {
				return err
			}

			return handoffs.Where(cobraCmd.Context())
		},
	}
}

func newHandoffIDCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "id NAME",
		Short:        "Print the ID of a handoff name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			id, err := handoff.ID(args[0])
			if err != nil {
				return fmt.Errorf("resolving id: %w", err)
			}

			cobraCmd.Println(id)

			return nil
		},
	}
}

func newHandoffNameCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "name ID",
		Short:        "Print the handoff name of an ID",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			name, err := handoff.Name(args[0])
			if err != nil {
				return fmt.Errorf("resolving name: %w", err)
			}

			cobraCmd.Println(name)

			return nil
		},
	}
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}

	return args[0]
}

// newHandoffs prepares handoff operations for the repository in the current
// directory. withAgent also checks the image and run configuration, which
// operations that only read the owner's repository do not need.
func newHandoffs(cobraCmd *cobra.Command, withAgent bool) (*handoff.Handoffs, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}

	currentDir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("getting working directory: %w", err)
	}

	handoffs := &handoff.Handoffs{
		Root:  cfg.HandoffRoot,
		Dir:   currentDir,
		Agent: nil,
		Out:   cobraCmd.OutOrStdout(),
		Err:   cobraCmd.ErrOrStderr(),
	}

	if !withAgent {
		return handoffs, nil
	}

	agent, err := newContainerAgent(cobraCmd.Context(), cfg, cobraCmd.ErrOrStderr())
	if err != nil {
		return nil, err
	}

	handoffs.Agent = agent

	return handoffs, nil
}

// ownerOnlyEnv must not reach the agent side: the owner's SSH agent would let
// the agent authenticate as the owner, and agent commits must keep the
// identity configured in the image.
var ownerOnlyEnv = []string{
	"SSH_AUTH_SOCK", "SSH_AGENT_PID",
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
}

// containerAgent runs handoff scripts in the chelly container with the
// workspace root as the current directory, the same way chelly run would
// from there, but as a child process with stdin and stdout connected to the
// caller's pipes and never a terminal.
type containerAgent struct {
	cfg       config.Config
	extraArgs []string
	envFiles  []string
	stderr    io.Writer
}

func newContainerAgent(ctx context.Context, cfg config.Config, stderr io.Writer) (containerAgent, error) {
	extraArgs, err := validateRunConfig(cfg)
	if err != nil {
		return containerAgent{}, err
	}

	if err := container.CheckImage(ctx, cfg.ContainerCmd); err != nil {
		return containerAgent{}, fmt.Errorf("checking image: %w", err)
	}

	envFiles, skipped, err := config.ResolveEnvFiles(cfg.EnvFiles, cfg.HandoffRoot)
	if err != nil {
		return containerAgent{}, fmt.Errorf("resolving env_files: %w", err)
	}

	for _, entry := range skipped {
		_, _ = fmt.Fprintf(stderr, "chelly: warning: env file %q not found, skipping\n", entry)
	}

	return containerAgent{cfg: cfg, extraArgs: extraArgs, envFiles: envFiles, stderr: stderr}, nil
}

func (a containerAgent) Run(
	ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer,
) error {
	root := a.cfg.HandoffRoot
	runArgs := container.RunArgs(container.RunConfig{
		ContainerCmd:     a.cfg.ContainerCmd,
		Workdir:          root,
		Init:             a.cfg.Init,
		AdditionalMounts: a.cfg.AdditionalMounts,
		InheritEnv:       withoutOwnerOnly(a.cfg.InheritEnv, func(name string) string { return name }),
		EnvFiles:         a.envFiles,
		ExtraArgs:        a.extraArgs,
	}, root, false, append([]string{"bash", "-euc", script, "bash"}, args...))

	cmd := exec.CommandContext(ctx, a.cfg.ContainerCmd, runArgs...) //nolint:gosec // configured runtime
	cmd.Dir = root
	cmd.Env = withoutOwnerOnly(os.Environ(), func(entry string) string {
		name, _, _ := strings.Cut(entry, "=")

		return name
	})
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = a.stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("running container: %w", err)
	}

	return nil
}

func withoutOwnerOnly(entries []string, name func(string) string) []string {
	return slices.DeleteFunc(slices.Clone(entries), func(entry string) bool {
		return slices.Contains(ownerOnlyEnv, name(entry))
	})
}
