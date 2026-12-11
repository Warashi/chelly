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

// Update replaces the clone with the tip of the recorded branch, or of HEAD
// for a clone created without a branch. The owner takes agent commits by
// cherry-pick, which changes their IDs, so the clone is reset rather than
// rebased; it must hold nothing the owner has not fetched. A branch the agent
// created is deleted, leaving the clone as create made it.
func (h *Handoffs) Update(ctx context.Context, name string) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	source := headRef
	if rec.branch != "" {
		source = "refs/heads/" + rec.branch
	}

	tip, err := owner.output(ctx, "rev-parse", "--verify", source+"^{commit}")
	if err != nil {
		return fmt.Errorf("%w: %s does not exist here", ErrHandoff, source)
	}

	state, err := h.requireCollected(ctx, owner, rec)
	if err != nil {
		return err
	}

	// A fast-forward take keeps the clone's tip ID while the clone stays on
	// the agent's branch, so the branch has to match as well.
	if state.head == tip && state.branch == rec.agentBranch() {
		short, _ := owner.output(ctx, "rev-parse", "--short", tip)

		return h.printf("%s is up to date at %s\n", rec.remote, short)
	}

	if err := h.moveClone(ctx, owner, rec, source, tip); err != nil {
		return err
	}

	return h.finishUpdate(ctx, owner, rec, tip)
}

func (h *Handoffs) moveClone(ctx context.Context, owner repo, rec record, source, tip string) error {
	subs, err := h.collectSubmodules(ctx, owner, tip)
	if err != nil {
		return err
	}

	args := []string{rec.agentBranch(), tip, source}

	if rec.base == tip {
		err = h.runScript(ctx, "update", rec.workspace, args, nil, io.Discard)
	} else {
		err = withBundle(ctx, owner, []string{"^" + rec.base, source}, func(bundle io.Reader) error {
			return h.runScript(ctx, "update", rec.workspace, args, bundle, io.Discard)
		})
	}

	if err != nil {
		return err
	}

	// The clone's submodules match the base, so only changed gitlinks are sent.
	for _, sub := range subs {
		previous, _ := owner.output(ctx, "rev-parse", "--verify", "--quiet", rec.base+":"+sub.path)
		if previous == sub.commit {
			continue
		}

		if err := h.sendSubmodule(ctx, owner, rec, sub); err != nil {
			return err
		}
	}

	return nil
}

func (h *Handoffs) finishUpdate(ctx context.Context, owner repo, rec record, tip string) error {
	if err := owner.run(ctx, nil, io.Discard, "config", rec.key("chelly-base"), tip); err != nil {
		return err
	}

	if err := deleteRemoteRefs(ctx, owner, rec); err != nil {
		return err
	}

	for _, path := range []string{rec.bundle, rec.bundle + ".tmp"} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}

	short, _ := owner.output(ctx, "rev-parse", "--short", tip)
	previous, _ := owner.output(ctx, "rev-parse", "--short", rec.base)

	return h.printf("updated %s to %s; previous base was %s\n", rec.remote, short, previous)
}
