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
	"path/filepath"
)

// Create makes a clone of HEAD, or of commit when it is not empty, under the
// workspace root and records it as the remote handoff-ID.
//
// A clone of commit leaves HEAD and the submodules alone: the commit is
// unrelated to the checkout, so the owner's submodule contents are not sent.
func (h *Handoffs) Create(ctx context.Context, name, commit string) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	handoffID, err := resolve(ctx, owner, name)
	if err != nil {
		return err
	}

	rec := newRecord(owner, handoffID)
	if owner.succeeds(ctx, "config", "--get", rec.key("url")) {
		return fmt.Errorf("%w: remote %s already exists", ErrHandoff, rec.remote)
	}

	proj, err := project(ctx, owner)
	if err != nil {
		return err
	}

	rec.workspace = filepath.Join(h.Root, proj, handoffID)

	subs, err := h.cloneTo(ctx, owner, &rec, commit)
	if err != nil {
		return err
	}

	if err := h.writeRecord(ctx, owner, rec); err != nil {
		return err
	}

	// Submodules are sent after the record exists so that remove can clean
	// up a create that fails halfway.
	for _, sub := range subs {
		if err := h.sendSubmodule(ctx, owner, rec, sub); err != nil {
			return err
		}
	}

	return h.printf("%s\n", rec.workspace)
}

func (h *Handoffs) cloneTo(ctx context.Context, owner repo, rec *record, commit string) ([]submodule, error) {
	if commit != "" {
		base, err := owner.output(ctx, "rev-parse", "--verify", "--quiet", commit+"^{commit}")
		if err != nil {
			return nil, fmt.Errorf("%w: commit %s does not exist here", ErrHandoff, commit)
		}

		rec.base = base

		return nil, h.cloneCommit(ctx, owner, *rec)
	}

	rec.branch, _ = owner.output(ctx, "symbolic-ref", "--quiet", "--short", headRef)

	base, err := owner.output(ctx, "rev-parse", "--verify", headRef+"^{commit}")
	if err != nil {
		return nil, err
	}

	rec.base = base

	subs, err := h.collectSubmodules(ctx, owner, base)
	if err != nil {
		return nil, err
	}

	err = withBundle(ctx, owner, []string{headRef}, func(bundle io.Reader) error {
		return h.runScript(ctx, "create", rec.workspace, []string{rec.base, rec.agentBranch()}, bundle, io.Discard)
	})

	return subs, err
}

// cloneCommit sends commit through a temporary ref, because a bundle needs a
// ref and HEAD must not move.
func (h *Handoffs) cloneCommit(ctx context.Context, owner repo, rec record) error {
	transfer := "refs/chelly-handoff/" + rec.id
	if err := owner.run(ctx, nil, io.Discard, "update-ref", transfer, rec.base); err != nil {
		return err
	}

	defer func() { _ = owner.run(context.WithoutCancel(ctx), nil, io.Discard, "update-ref", "-d", transfer) }()

	err := withBundle(ctx, owner, []string{transfer}, func(bundle io.Reader) error {
		return h.runScript(ctx, "create", rec.workspace, []string{rec.base, rec.id}, bundle, io.Discard)
	})
	if err != nil {
		return fmt.Errorf("%w: cannot create %s: %w", ErrHandoff, rec.workspace, err)
	}

	return nil
}

func (h *Handoffs) writeRecord(ctx context.Context, owner repo, rec record) error {
	if err := os.MkdirAll(filepath.Dir(rec.bundle), dirPerm); err != nil {
		return fmt.Errorf("creating bundle directory: %w", err)
	}

	steps := [][]string{
		{"remote", "add", rec.remote, rec.bundle},
		{gitConfig, rec.key("chelly-base"), rec.base},
		{gitConfig, rec.key("chelly-workspace"), rec.workspace},
	}
	if rec.branch != "" {
		steps = append(steps, []string{gitConfig, rec.key("chelly-branch"), rec.branch})
	}

	for _, step := range steps {
		if err := owner.run(ctx, nil, io.Discard, step...); err != nil {
			return err
		}
	}

	return nil
}
