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
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ClonesLabel names the label that lists, as a JSON array, the handoff clones
// a container writes to. Docker's inspect does not show the subpath of a
// volume mount, so the mounts themselves cannot tell which clones are in use.
const ClonesLabel = "io.github.warashi.chelly.clones"

// ClonesLabelArgs returns the runtime arguments that label a container with
// the clones it writes to.
func ClonesLabelArgs(clones []string) []string {
	if len(clones) == 0 {
		return nil
	}

	value, err := json.Marshal(clones)
	if err != nil {
		panic(err) // a []string always marshals
	}

	return []string{"--label", ClonesLabel + "=" + string(value)}
}

// ClonesInUse returns the clones that running containers are labeled with.
func ClonesInUse(ctx context.Context, containerCmd string) ([]string, error) {
	out, err := exec.CommandContext(ctx, containerCmd, "ps", "--quiet", "--filter", "label="+ClonesLabel).Output()
	if err != nil {
		return nil, fmt.Errorf("listing running containers: %w", err)
	}

	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}

	// A container that stops between ps and inspect makes inspect exit non-zero
	// while it still prints the others, so only a failure to start counts.
	format := `{{index .Config.Labels "` + ClonesLabel + `"}}`
	out, err = exec.CommandContext(ctx, containerCmd, //nolint:gosec // configured runtime
		append([]string{"inspect", "--format", format}, ids...)...).Output()

	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return nil, fmt.Errorf("inspecting running containers: %w", err)
	}

	var clones []string

	for line := range strings.Lines(string(out)) {
		var labeled []string
		if json.Unmarshal([]byte(line), &labeled) == nil {
			clones = append(clones, labeled...)
		}
	}

	return clones, nil
}
