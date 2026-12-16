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

package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrBusy is returned when another container still writes to a clone after the wait.
var ErrBusy = errors.New("clone in use by another container")

// InUse lists the clones the running containers write to.
type InUse func(ctx context.Context) ([]string, error)

// WaitUntilFree waits up to wait until no running container writes to one of
// targets. A restarted agent starts before the runtime removes the container
// it replaces, so a busy clone is retried every interval.
func WaitUntilFree(ctx context.Context, inUse InUse, targets []string, wait, interval time.Duration) error {
	if len(targets) == 0 {
		return nil
	}

	deadline := time.Now().Add(wait)

	for {
		used, err := inUse(ctx)
		if err != nil {
			return fmt.Errorf("checking clones in use: %w", err)
		}

		busy := busyTargets(used, targets)
		if len(busy) == 0 {
			return nil
		}

		if !time.Now().Before(deadline) {
			return fmt.Errorf("%w: %s", ErrBusy, strings.Join(busy, " "))
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for clones: %w", ctx.Err())
		case <-time.After(interval):
		}
	}
}

func busyTargets(used, targets []string) []string {
	var busy []string

	for _, target := range targets {
		if slices.Contains(used, target) {
			busy = append(busy, target)
		}
	}

	slices.Sort(busy)

	return slices.Compact(busy)
}
