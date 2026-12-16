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
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/spf13/cobra"
)

const (
	// hookProfileEnv, hookMountsEnv, hookClonesEnv, and hookVolumeEnv tell
	// pre_run commands the selected profile, the bind mounts of the run, the
	// clones it mounts as subpaths of the handoff volume, and that volume.
	hookProfileEnv = "CHELLY_AGENT_PROFILE"
	hookMountsEnv  = "CHELLY_RUN_MOUNTS"
	hookClonesEnv  = "CHELLY_RUN_CLONES"
	hookVolumeEnv  = "CHELLY_HANDOFF_VOLUME"
)

// ErrUnknownProfile is returned when --profile names a profile the configuration lacks.
var ErrUnknownProfile = errors.New("unknown profile")

// ErrEmptyHook is returned when a pre_run entry has no command.
var ErrEmptyHook = errors.New("empty pre_run command")

// profileOf returns the named profile; a missing profile is empty unless
// required, so a configuration without it adds nothing.
func profileOf(cfg config.Config, name string, required bool) (config.Profile, error) {
	profile, ok := cfg.Profiles[name]
	if !ok && required {
		return profile, fmt.Errorf("%w '%s'", ErrUnknownProfile, name)
	}

	if err := container.ValidateRunExtraArgs(profile.RunArgs); err != nil {
		return profile, fmt.Errorf("validating profiles.%s.run_args: %w", name, err)
	}

	return profile, nil
}

// hookMounts is what the pre_run commands learn about the mounts of a run.
type hookMounts struct {
	binds  []string
	clones []string
	volume string
}

// runHooks runs each pre_run command in dir with the profile name and the
// mounts in its environment. Their output goes to stderr, because stdout
// belongs to the container.
func runHooks(ctx context.Context, hooks [][]string, dir, profile string, mounts hookMounts, stderr io.Writer) error {
	env := append(
		os.Environ(),
		hookProfileEnv+"="+profile,
		hookMountsEnv+"="+strings.Join(mounts.binds, ","),
		hookClonesEnv+"="+strings.Join(mounts.clones, ","),
		hookVolumeEnv+"="+mounts.volume,
	)

	for _, hook := range hooks {
		if len(hook) == 0 {
			return fmt.Errorf("profiles.%s: %w", profile, ErrEmptyHook)
		}

		cmd := exec.CommandContext(ctx, hook[0], hook[1:]...) //nolint:gosec // configured by the owner
		cmd.Dir = dir
		cmd.Env = env
		cmd.Stdout = stderr
		cmd.Stderr = stderr

		if err := cmd.Run(); err != nil {
			return fmt.Errorf("running pre_run %q of profile %s: %w", hook, profile, err)
		}
	}

	return nil
}

func completeProfile(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	return withPrefix(slices.Sorted(maps.Keys(cfg.Profiles)), toComplete), cobra.ShellCompDirectiveNoFileComp
}
