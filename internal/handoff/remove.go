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

package handoff

import (
	"context"
	"fmt"
	"io"
	"os"
)

// Remove deletes the clone, the remote, and its bundle. Without force it
// refuses while the clone holds commits the owner has not fetched or
// uncommitted changes. A clone that is already gone is not an error.
func (h *Handoffs) Remove(ctx context.Context, name string, force bool) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	handoffID, err := resolve(ctx, owner, name)
	if err != nil {
		return err
	}

	rec := newRecord(owner, handoffID)

	if owner.succeeds(ctx, "config", "--get", rec.key("chelly-workspace")) {
		if err := h.removeClone(ctx, owner, name, force); err != nil {
			return err
		}
	}

	if owner.succeeds(ctx, "config", "--get", rec.key("url")) {
		if err := owner.run(ctx, nil, io.Discard, "remote", "remove", rec.remote); err != nil {
			return err
		}
	}

	for _, path := range []string{rec.bundle, rec.bundle + ".tmp"} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}

	return h.printf("removed %s\n", rec.remote)
}

func (h *Handoffs) removeClone(ctx context.Context, owner repo, name string, force bool) error {
	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	state, err := h.probe(ctx, rec)
	if err != nil {
		return err
	}

	if state.missing {
		return nil
	}

	if !force {
		if !owner.succeeds(ctx, "cat-file", "-e", state.head+"^{commit}") {
			return fmt.Errorf("%w: agent commit %s is not in this repository; run fetch first or pass --force",
				ErrHandoff, state.head)
		}

		if state.dirty != 0 {
			return fmt.Errorf("%w: agent workspace has uncommitted changes; pass --force to discard them", ErrHandoff)
		}
	}

	return h.runScript(ctx, "remove", rec.workspace, nil, nil, io.Discard)
}
