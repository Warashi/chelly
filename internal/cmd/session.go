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
	"github.com/Warashi/chelly/internal/session"
	"github.com/spf13/cobra"
)

// startSession returns the mounts of --handoff and sets the session name.
func startSession(
	ctx context.Context, cfg *config.Config, opts runOptions, currentDir string, stderr io.Writer,
) ([]string, error) {
	mounts, err := handoffSession(ctx, *cfg, opts, currentDir, stderr)
	if err != nil {
		return nil, err
	}

	return mounts, nameSession(cfg, opts, len(mounts) > 0, currentDir)
}

// handoffSession returns the mounts of the handoff name and waits until no
// other container uses a clone this run writes to: the collected clones and
// the clone around the working directory.
func handoffSession(
	ctx context.Context, cfg config.Config, opts runOptions, currentDir string, stderr io.Writer,
) ([]string, error) {
	handoffRoot := session.New(cfg.HandoffRoot, cfg.HandoffGhqRoot, cfg.AdditionalMounts)
	name, collect := opts.handoff, opts.handoffSet

	if session.IsDefaultBranch(name) {
		_, _ = fmt.Fprintf(stderr, "chelly: '%s' is a default branch name; starting a single session\n", name)

		collect = false
	}

	var plan session.Plan

	if collect {
		var err error
		if plan, err = handoffRoot.Collect(name); err != nil {
			return nil, fmt.Errorf("collecting handoff clones: %w", err)
		}

		for _, clone := range plan.Skipped {
			_, _ = fmt.Fprintf(stderr, "chelly: %s is not mounted; its project is always mounted from its own clone\n", clone)
		}
	}

	targets := plan.Targets
	if clone, ok := handoffRoot.Target(currentDir); ok && !slices.Contains(targets, clone) {
		targets = append(targets, clone)
	}

	sources := func(ctx context.Context) ([]string, error) {
		return container.MountSources(ctx, cfg.ContainerCmd)
	}

	if err := session.WaitUntilFree(ctx, sources, targets, busyWait, busyInterval); err != nil {
		return nil, fmt.Errorf("starting the session: %w", err)
	}

	return plan.Mounts, nil
}

// nameSession sets the session name for the container: --session-name, the
// collected handoff, or the place the run starts in.
func nameSession(cfg *config.Config, opts runOptions, collected bool, currentDir string) error {
	name := opts.session

	switch {
	case opts.sessionSet:
	case collected:
		name = opts.handoff
	default:
		name = session.New(cfg.HandoffRoot, cfg.HandoffGhqRoot, cfg.AdditionalMounts).Name(currentDir)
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

func completeHandoff(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	handoffRoot := session.New(cfg.HandoffRoot, cfg.HandoffGhqRoot, cfg.AdditionalMounts)

	var names []string
	for _, candidate := range handoffRoot.Candidates(toComplete) {
		names = append(names, candidate.Name+"\t"+strings.Join(candidate.Projects, ", "))
	}

	return names, cobra.ShellCompDirectiveNoFileComp
}

func completeProfile(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	return withPrefix(cfg.Profiles, toComplete), cobra.ShellCompDirectiveNoFileComp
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
