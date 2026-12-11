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
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
)

const probeLines = 3

// probe is the clone's state as the agent side reports it.
type probe struct {
	missing bool
	head    string
	branch  string
	dirty   int
}

func (h *Handoffs) probe(ctx context.Context, rec record) (probe, error) {
	var out bytes.Buffer
	if err := h.runScript(ctx, "probe", rec.workspace, nil, nil, &out); err != nil {
		return probe{}, fmt.Errorf("%w: cannot probe agent workspace %s: %w", ErrHandoff, rec.workspace, err)
	}

	text := strings.TrimSuffix(out.String(), "\n")
	if text == "missing" {
		return probe{missing: true, head: "", branch: "", dirty: 0}, nil
	}

	lines := strings.Split(text, "\n")
	if len(lines) != probeLines {
		return probe{}, fmt.Errorf("%w: unexpected probe output %q", ErrHandoff, text)
	}

	dirty, err := strconv.Atoi(strings.TrimSpace(lines[2]))
	if err != nil {
		return probe{}, fmt.Errorf("%w: unexpected probe output %q", ErrHandoff, text)
	}

	return probe{missing: false, head: lines[0], branch: lines[1], dirty: dirty}, nil
}

// probeExisting is probe for operations that need the clone to exist.
func (h *Handoffs) probeExisting(ctx context.Context, rec record) (probe, error) {
	state, err := h.probe(ctx, rec)
	if err != nil {
		return probe{}, err
	}

	if state.missing {
		return probe{}, fmt.Errorf("%w: agent workspace %s is missing; run create", ErrHandoff, rec.workspace)
	}

	return state, nil
}

// requireCollected refuses to touch a clone whose work the owner has not
// fetched yet.
func (h *Handoffs) requireCollected(ctx context.Context, owner repo, rec record) (probe, error) {
	state, err := h.probeExisting(ctx, rec)
	if err != nil {
		return probe{}, err
	}

	if !owner.succeeds(ctx, "cat-file", "-e", state.head+"^{commit}") {
		return probe{}, fmt.Errorf("%w: agent commit %s is not in this repository; run fetch first",
			ErrHandoff, state.head)
	}

	if state.dirty != 0 {
		return probe{}, fmt.Errorf("%w: agent workspace has uncommitted changes; commit and fetch, or discard them first",
			ErrHandoff)
	}

	return state, nil
}
