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

package container

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// mountSourceFormat prints one mount source per line for podman and docker inspect.
const mountSourceFormat = `{{range .Mounts}}{{.Source}}{{"\n"}}{{end}}`

// MountSources returns the mount sources of every running container.
func MountSources(ctx context.Context, containerCmd string) ([]string, error) {
	out, err := exec.CommandContext(ctx, containerCmd, "ps", "--quiet").Output()
	if err != nil {
		return nil, fmt.Errorf("listing running containers: %w", err)
	}

	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}

	// A container that stops between ps and inspect makes inspect exit non-zero
	// while it still prints the others, so only a failure to start counts.
	out, err = exec.CommandContext(ctx, containerCmd, //nolint:gosec
		append([]string{"inspect", "--format", mountSourceFormat}, ids...)...).Output()

	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("inspecting running containers: %w", err)
	}

	var sources []string

	for line := range strings.Lines(string(out)) {
		if source := strings.TrimSuffix(line, "\n"); source != "" {
			sources = append(sources, source)
		}
	}

	return sources, nil
}
