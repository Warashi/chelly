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
	"github.com/Warashi/chelly/internal/progstatus"
	"github.com/spf13/cobra"
)

const (
	flagHandoff   = "handoff"
	flagProfile   = "profile"
	flagWorkspace = "workspace"
	flagSession   = "session-name"

	// sessionNameEnv carries the session name into the container, where, e.g.,
	// the entrypoint can hand it to the agent.
	sessionNameEnv = "CHELLY_SESSION_NAME"

	busyInterval = 500 * time.Millisecond
)

// ErrEmptySessionName is returned when --session-name is empty.
var ErrEmptySessionName = errors.New("empty session name")

// ErrNoWorkdir is returned when a run that does not mount the current
// directory has no place to work in.
var ErrNoWorkdir = errors.New("no working directory: mount_cwd is false and workdir is not set")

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

The clones of handoff_always are mounted at their ghq paths; --handoff NAME
also mounts every agent clone of the handoff NAME there.
--profile NAME adds the runtime arguments of the configured profile NAME and runs
its pre_run commands first; without it, the profile "default" applies.
--workspace NAME adds the mounts of the configured workspace NAME.
The session name is passed as CHELLY_SESSION_NAME.`,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			opts.handoffSet = cobraCmd.Flags().Changed(flagHandoff)
			opts.profileSet = cobraCmd.Flags().Changed(flagProfile)
			opts.workspaceSet = cobraCmd.Flags().Changed(flagWorkspace)
			opts.sessionSet = cobraCmd.Flags().Changed(flagSession)

			status := newStatus()
			status.Working(cobraCmd.CommandPath())

			err := run(cobraCmd.Context(), opts, args, cobraCmd.ErrOrStderr(), status)
			if err != nil {
				status.Error(cobraCmd.CommandPath() + ": " + err.Error())
			}

			return err
		},
	}

	// Flags end at the first argument, so the container command keeps its own flags.
	runCmd.Flags().SetInterspersed(false)
	runCmd.Flags().StringVar(&opts.handoff, flagHandoff, "", "mount every agent clone of the handoff `NAME`")
	runCmd.Flags().StringVar(&opts.profile, flagProfile, "", "use the profile `NAME` instead of default")
	runCmd.Flags().StringVar(&opts.workspace, flagWorkspace, "", "add the mounts of the workspace `NAME`")
	runCmd.Flags().StringVar(&opts.session, flagSession, "", "name the session `NAME` instead of after where it runs")

	_ = runCmd.RegisterFlagCompletionFunc(flagHandoff, completeHandoff)
	_ = runCmd.RegisterFlagCompletionFunc(flagProfile, completeProfile)
	_ = runCmd.RegisterFlagCompletionFunc(flagWorkspace, completeWorkspace)

	return runCmd
}

func run(ctx context.Context, opts runOptions, args []string, stderr io.Writer, status progstatus.Reporter) error {
	cfg, err := loadRunConfig(opts)
	if err != nil {
		return err
	}

	profileName, profile, extraArgs, err := runtimeArgs(cfg, opts)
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

	mounts, err := startSession(ctx, &cfg, opts, currentDir, stderr)
	if err != nil {
		return err
	}

	hookEnv := hookMounts{binds: cfg.AdditionalMounts, clones: subpaths(mounts.clones), volume: cfg.HandoffVolume}
	if err := runHooks(ctx, profile.PreRun, currentDir, profileName, hookEnv, stderr); err != nil {
		return err
	}

	envFiles, err := resolveEnvFiles(cfg, currentDir, stderr)
	if err != nil {
		return err
	}

	mountedDir, autoMounts := currentDirMounts(cfg, currentDir)

	tty := container.IsTTY(os.Stdin) && container.IsTTY(os.Stdout)
	containerArgs := container.RunArgs(container.RunConfig{
		ContainerCmd:     cfg.ContainerCmd,
		Workdir:          cfg.Workdir,
		Init:             cfg.Init,
		AdditionalMounts: cfg.AdditionalMounts,
		MountArgs:        mounts.args,
		InheritEnv:       cfg.InheritEnv,
		EnvFiles:         envFiles,
		ExtraArgs:        append(extraArgs, container.ClonesLabelArgs(mounts.targets)...),
	}, mountedDir, tty, args, autoMounts...)

	// The runtime keeps this process, so nothing would end a report left here.
	status.Clear()

	return execContainer(cfg.ContainerCmd, containerArgs)
}

// currentDirMounts returns the current directory and the parent of the Git
// common dir of a linked worktree around it, unless mount_cwd is false.
func currentDirMounts(cfg config.Config, currentDir string) (string, []string) {
	if !cfg.MountCwd {
		return "", nil
	}

	autoMounts := []string{}
	if commonParent, ok := git.LinkedWorktreeCommonParent(currentDir); ok {
		autoMounts = append(autoMounts, commonParent)
	}

	return currentDir, autoMounts
}

// runtimeArgs returns --profile, or the default profile when it is not given,
// and the runtime arguments of the run followed by those of the profile.
func runtimeArgs(cfg config.Config, opts runOptions) (string, config.Profile, []string, error) {
	name := config.DefaultProfile
	if opts.profileSet {
		name = opts.profile
	}

	profile, err := profileOf(cfg, name, opts.profileSet)
	if err != nil {
		return name, profile, nil, err
	}

	extraArgs, err := validateRunConfig(cfg)
	if err != nil {
		return name, profile, nil, err
	}

	return name, profile, append(extraArgs, profile.RunArgs...), nil
}

func resolveEnvFiles(cfg config.Config, dir string, stderr io.Writer) ([]string, error) {
	envFiles, skipped, err := config.ResolveEnvFiles(cfg.EnvFiles, dir)
	if err != nil {
		return nil, fmt.Errorf("resolving env_files: %w", err)
	}

	for _, entry := range skipped {
		_, _ = fmt.Fprintf(stderr, "chelly: warning: env file %q not found, skipping\n", entry)
	}

	return envFiles, nil
}

// loadRunConfig loads the configuration a run sees: --workspace adds its
// mounts after the configured ones.
func loadRunConfig(opts runOptions) (config.Config, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return cfg, fmt.Errorf("loading config: %w", err)
	}

	if opts.workspaceSet {
		workspace, ok := cfg.Workspaces[opts.workspace]
		if !ok {
			return cfg, fmt.Errorf("%w '%s'", ErrUnknownWorkspace, opts.workspace)
		}

		cfg.AdditionalMounts = append(slices.Clone(cfg.AdditionalMounts), workspace.AdditionalMounts...)
	}

	return cfg, nil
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
