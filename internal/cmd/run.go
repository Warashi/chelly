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
	"io"
	"os"
	"slices"
	"time"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/git"
	"github.com/spf13/cobra"
)

const (
	flagHandoff   = "handoff"
	flagProfile   = "profile"
	flagWorkspace = "workspace"
	flagSession   = "session-name"

	// agentProfileEnv names the selected profile for the container runtime, so a
	// runtime wrapper can pick, e.g., the network of the profile.
	agentProfileEnv = "CHELLY_AGENT_PROFILE"

	// sessionNameEnv carries the session name into the container, where, e.g.,
	// the entrypoint can hand it to the agent.
	sessionNameEnv = "CHELLY_SESSION_NAME"

	busyInterval = 500 * time.Millisecond
)

// ErrUnknownProfile is returned when --profile names a profile the configuration lacks.
var ErrUnknownProfile = errors.New("unknown profile")

// ErrEmptySessionName is returned when --session-name is empty.
var ErrEmptySessionName = errors.New("empty session name")

// ErrUnknownWorkspace is returned when --workspace names a workspace the configuration lacks.
var ErrUnknownWorkspace = errors.New("unknown workspace")

// execContainer replaces the process with the container runtime; tests swap it.
var execContainer = container.Exec

// busyWait is how long a run waits for another container to release a clone.
var busyWait = 10 * time.Second

type runOptions struct {
	handoff   string
	profile   string
	workspace string
	session   string
	// The Set fields tell an empty NAME from a missing flag.
	handoffSet   bool
	profileSet   bool
	workspaceSet bool
	sessionSet   bool
}

func newRunCommand() *cobra.Command {
	opts := runOptions{
		handoff: "", profile: "", workspace: "", session: "",
		handoffSet: false, profileSet: false, workspaceSet: false, sessionSet: false,
	}

	runCmd := &cobra.Command{
		Use:   "run [--handoff NAME] [--profile NAME] [--workspace NAME] [--session-name NAME] [--] [command [args...]]",
		Short: "Run a command in the chelly container",
		Long: `Run a command inside the chelly container, mounting the current directory.

--handoff NAME also mounts every agent clone of the handoff NAME at its ghq path.
--profile NAME passes the profile NAME to the runtime as CHELLY_AGENT_PROFILE.
--workspace NAME adds the mounts of the configured workspace NAME.
The session name is passed as CHELLY_SESSION_NAME.`,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			opts.handoffSet = cobraCmd.Flags().Changed(flagHandoff)
			opts.profileSet = cobraCmd.Flags().Changed(flagProfile)
			opts.workspaceSet = cobraCmd.Flags().Changed(flagWorkspace)
			opts.sessionSet = cobraCmd.Flags().Changed(flagSession)

			return run(cobraCmd.Context(), opts, args, cobraCmd.ErrOrStderr())
		},
	}

	// Flags end at the first argument, so the container command keeps its own flags.
	runCmd.Flags().SetInterspersed(false)
	runCmd.Flags().StringVar(&opts.handoff, flagHandoff, "", "mount every agent clone of the handoff `NAME`")
	runCmd.Flags().StringVar(&opts.profile, flagProfile, "", "pass the profile `NAME` to the runtime")
	runCmd.Flags().StringVar(&opts.workspace, flagWorkspace, "", "add the mounts of the workspace `NAME`")
	runCmd.Flags().StringVar(&opts.session, flagSession, "", "name the session `NAME` instead of after where it runs")

	_ = runCmd.RegisterFlagCompletionFunc(flagHandoff, completeHandoff)
	_ = runCmd.RegisterFlagCompletionFunc(flagProfile, completeProfile)
	_ = runCmd.RegisterFlagCompletionFunc(flagWorkspace, completeWorkspace)

	return runCmd
}

func run(ctx context.Context, opts runOptions, args []string, stderr io.Writer) error {
	cfg, err := loadRunConfig(opts)
	if err != nil {
		return err
	}

	extraArgs, err := validateRunConfig(cfg)
	if err != nil {
		return err
	}

	if err := container.CheckImage(ctx, cfg.ContainerCmd); err != nil {
		return fmt.Errorf("checking image: %w", err)
	}

	currentDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getting working directory: %w", err)
	}

	sessionMounts, err := startSession(ctx, &cfg, opts, currentDir, stderr)
	if err != nil {
		return err
	}

	envFiles, skipped, err := config.ResolveEnvFiles(cfg.EnvFiles, currentDir)
	if err != nil {
		return fmt.Errorf("resolving env_files: %w", err)
	}

	for _, entry := range skipped {
		_, _ = fmt.Fprintf(stderr, "chelly: warning: env file %q not found, skipping\n", entry)
	}

	autoMounts := []string{}
	if commonParent, ok := git.LinkedWorktreeCommonParent(currentDir); ok {
		autoMounts = append(autoMounts, commonParent)
	}

	tty := container.IsTTY(os.Stdin) && container.IsTTY(os.Stdout)
	containerArgs := container.RunArgs(container.RunConfig{
		ContainerCmd:     cfg.ContainerCmd,
		Workdir:          cfg.Workdir,
		Init:             cfg.Init,
		AdditionalMounts: append(cfg.AdditionalMounts, sessionMounts...),
		InheritEnv:       cfg.InheritEnv,
		EnvFiles:         envFiles,
		ExtraArgs:        extraArgs,
	}, currentDir, tty, args, autoMounts...)

	return execContainer(cfg.ContainerCmd, containerArgs)
}

// loadRunConfig loads the configuration a run sees: --handoff starts in the
// session directory, and --workspace adds its mounts after the configured ones.
func loadRunConfig(opts runOptions) (config.Config, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return cfg, fmt.Errorf("loading config: %w", err)
	}

	if opts.handoffSet && cfg.HandoffSession != "" {
		if err := os.Chdir(cfg.HandoffSession); err != nil {
			return cfg, fmt.Errorf("entering the handoff session directory: %w", err)
		}

		// The working directory decides the default workdir, so load again.
		if cfg, err = config.LoadConfig(); err != nil {
			return cfg, fmt.Errorf("loading config: %w", err)
		}
	}

	if opts.workspaceSet {
		workspace, ok := cfg.Workspaces[opts.workspace]
		if !ok {
			return cfg, fmt.Errorf("%w '%s'", ErrUnknownWorkspace, opts.workspace)
		}

		cfg.AdditionalMounts = append(slices.Clone(cfg.AdditionalMounts), workspace.AdditionalMounts...)
	}

	return cfg, selectProfile(cfg, opts)
}

// selectProfile sets the profile for the runtime, and removes an inherited one
// so that a run without --profile gets the runtime's default.
func selectProfile(cfg config.Config, opts runOptions) error {
	if !opts.profileSet {
		return unsetenv(agentProfileEnv)
	}

	if !slices.Contains(cfg.Profiles, opts.profile) {
		return fmt.Errorf("%w '%s'", ErrUnknownProfile, opts.profile)
	}

	if err := os.Setenv(agentProfileEnv, opts.profile); err != nil {
		return fmt.Errorf("setting %s: %w", agentProfileEnv, err)
	}

	return nil
}

func unsetenv(name string) error {
	if err := os.Unsetenv(name); err != nil {
		return fmt.Errorf("unsetting %s: %w", name, err)
	}

	return nil
}

// validateRunConfig checks the run-related configuration and returns the extra
// runtime arguments that apply to `run`.
func validateRunConfig(cfg config.Config) ([]string, error) {
	if err := config.ValidateInheritEnv(cfg.InheritEnv); err != nil {
		return nil, fmt.Errorf("validating inherit_env: %w", err)
	}

	if err := config.ValidateRuntimeOptions(cfg.RuntimeOptions); err != nil {
		return nil, fmt.Errorf("validating runtime_options: %w", err)
	}

	extraArgs := config.ResolveRuntimeArgs(cfg, config.SubcommandRun)
	if err := container.ValidateRunExtraArgs(extraArgs); err != nil {
		return nil, fmt.Errorf("validating runtime_options: %w", err)
	}

	return extraArgs, nil
}
