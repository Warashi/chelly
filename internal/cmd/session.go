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
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/handoff"
	"github.com/Warashi/chelly/internal/session"
	"github.com/spf13/cobra"
)

// sessionMounts is what the handoff clones add to a run.
type sessionMounts struct {
	// args are the runtime arguments that mount the clones.
	args []string
	// clones are the mounted clones, the always mounted ones first.
	clones []session.Clone
	// targets are the clones the run writes to.
	targets []string
}

// startSession returns the mounts of the handoff clones of the run, once no
// other container writes to the clones it writes to, sets the workdir when
// none is configured, and sets the session name.
func startSession(
	ctx context.Context, cfg *config.Config, opts runOptions, currentDir string, stderr io.Writer,
) (sessionMounts, error) {
	mounts, collected, err := handoffSession(ctx, *cfg, opts, stderr)
	if err != nil {
		return mounts, err
	}

	if cfg.Workdir == "" {
		if len(mounts.clones) == 0 {
			return mounts, ErrNoWorkdir
		}

		cfg.Workdir = cfg.HandoffGhqRoot + "/" + mounts.clones[0].Project
	}

	if err := nameSession(cfg, opts, mounts, collected, currentDir); err != nil {
		return mounts, err
	}

	return mounts, nil
}

// handoffSession returns the mounts of the always mounted clones and of the
// clones of --handoff, and whether it collected any of the latter.
func handoffSession(
	ctx context.Context, cfg config.Config, opts runOptions, stderr io.Writer,
) (sessionMounts, bool, error) {
	mounts := sessionMounts{args: nil, clones: nil, targets: nil}

	name, collect, err := handoffName(opts, stderr)
	if err != nil {
		return mounts, false, err
	}

	if !collect && len(cfg.HandoffAlways) == 0 {
		return mounts, false, nil
	}

	handoffRoot, err := listClones(ctx, cfg, stderr)
	if err != nil {
		return mounts, false, err
	}

	plan, err := handoffRoot.Plan(cfg.HandoffAlways, name, collect)
	if err != nil {
		return mounts, false, fmt.Errorf("collecting handoff clones: %w", err)
	}

	for _, clone := range plan.Skipped {
		_, _ = fmt.Fprintf(stderr, "chelly: %s is not mounted; its project is always mounted from another clone\n",
			clone.Subpath())
	}

	if mounts.args, err = cloneMountArgs(cfg, plan.Clones); err != nil {
		return mounts, false, err
	}

	inUse := func(ctx context.Context) ([]string, error) {
		return container.ClonesInUse(ctx, cfg.ContainerCmd)
	}

	if err := session.WaitUntilFree(ctx, inUse, plan.Targets, busyWait, busyInterval); err != nil {
		return mounts, false, fmt.Errorf("starting the session: %w", err)
	}

	mounts.clones, mounts.targets = plan.Clones, plan.Targets

	return mounts, plan.Collected, nil
}

// handoffName returns the name of --handoff and whether to collect its
// clones: not for a default branch name, which every repository has.
func handoffName(opts runOptions, stderr io.Writer) (string, bool, error) {
	name, collect := opts.handoff, opts.handoffSet

	if session.IsDefaultBranch(name) {
		_, _ = fmt.Fprintf(stderr, "chelly: '%s' is a default branch name; starting without its clones\n", name)

		return name, false, nil
	}

	if collect {
		if _, err := handoff.ID(name); err != nil {
			return name, false, fmt.Errorf("resolving handoff name: %w", err)
		}
	}

	return name, collect, nil
}

// cloneMountArgs returns the runtime arguments that mount each clone of the
// handoff volume at its ghq path.
func cloneMountArgs(cfg config.Config, clones []session.Clone) ([]string, error) {
	volumeMounts := make([]container.VolumeMount, 0, len(clones))
	for _, clone := range clones {
		volumeMounts = append(volumeMounts, container.VolumeMount{
			Volume: cfg.HandoffVolume, Subpath: clone.Subpath(), Target: cfg.HandoffGhqRoot + "/" + clone.Project,
		})
	}

	args, err := container.VolumeMountArgs(cfg.ContainerCmd, volumeMounts)
	if err != nil {
		return nil, fmt.Errorf("mounting handoff clones: %w", err)
	}

	return args, nil
}

// listClones returns the handoff root with the clones the agent finds in it.
func listClones(ctx context.Context, cfg config.Config, stderr io.Writer) (session.Root, error) {
	agent, err := newContainerAgent(ctx, cfg, stderr)
	if err != nil {
		return session.Root{}, err
	}

	handoffs := &handoff.Handoffs{Root: cfg.HandoffRoot, Dir: "", Agent: agent, Out: io.Discard, Err: stderr}

	clones, err := handoffs.Clones(ctx)
	if err != nil {
		return session.Root{}, fmt.Errorf("listing handoff clones: %w", err)
	}

	return session.New(cfg.HandoffRoot, clones), nil
}

// nameSession sets the session name for the container: --session-name, the
// collected handoff, the first clone when the current directory is not
// mounted, or else the place the run starts in.
func nameSession(cfg *config.Config, opts runOptions, mounts sessionMounts, collected bool, currentDir string) error {
	name := opts.session

	switch {
	case opts.sessionSet:
	case collected:
		name = opts.handoff
	case !cfg.MountCwd && len(mounts.clones) > 0:
		name = mounts.clones[0].Name()
	default:
		name = session.Name(currentDir)
	}

	if name == "" {
		return ErrEmptySessionName
	}

	if err := os.Setenv(sessionNameEnv, name); err != nil {
		return fmt.Errorf("setting %s: %w", sessionNameEnv, err)
	}

	if !slices.Contains(cfg.InheritEnv, sessionNameEnv) {
		cfg.InheritEnv = append(slices.Clone(cfg.InheritEnv), sessionNameEnv)
	}

	return nil
}

// subpaths returns where the clones live in the handoff volume.
func subpaths(clones []session.Clone) []string {
	paths := make([]string, 0, len(clones))
	for _, clone := range clones {
		paths = append(paths, clone.Subpath())
	}

	return paths
}

func completeHandoff(cobraCmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	handoffRoot, err := listClones(cobraCmd.Context(), cfg, io.Discard)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var names []string
	for _, candidate := range handoffRoot.Candidates(toComplete, cfg.HandoffAlways) {
		names = append(names, candidate.Name+"\t"+strings.Join(candidate.Projects, ", "))
	}

	return names, cobra.ShellCompDirectiveNoFileComp
}

func completeWorkspace(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	return withPrefix(slices.Sorted(maps.Keys(cfg.Workspaces)), toComplete), cobra.ShellCompDirectiveNoFileComp
}

func withPrefix(names []string, prefix string) []string {
	var matched []string

	for _, name := range names {
		if strings.HasPrefix(name, prefix) {
			matched = append(matched, name)
		}
	}

	return matched
}
