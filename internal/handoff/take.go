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
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

var (
	// ErrUnchecked is returned by Take when the fetched tip did not pass the
	// check of the last fetch.
	ErrUnchecked = errors.New("fetched commits did not pass the check")
	// ErrTakeStopped is returned by Take when cherry-pick stopped on a
	// conflict; the cherry-pick is left in progress.
	ErrTakeStopped = errors.New("cherry-pick stopped")
)

// TakeOptions narrows what Take applies and whether the clone follows.
type TakeOptions struct {
	Commits  []string
	Force    bool
	NoUpdate bool
}

// Range returns the commits the last fetch received, as BASE..REF for git log.
func (h *Handoffs) Range(ctx context.Context, name string) (string, error) {
	owner, err := h.open(ctx)
	if err != nil {
		return "", err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return "", err
	}

	base, tip, err := fetched(ctx, owner, rec)
	if err != nil {
		return "", err
	}

	return base + ".." + tip, nil
}

// Take cherry-picks the fetched commits onto HEAD without fast-forwarding, so
// that each commit is recreated with the owner's identity and signature, and
// then updates the clone to the result.
func (h *Handoffs) Take(ctx context.Context, name string, opts TakeOptions) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	commits, err := takeCommits(ctx, owner, rec, opts)
	if err != nil {
		return err
	}

	// --allow-empty keeps commits the agent made empty, and --empty=drop skips
	// those already taken, as after taking some COMMITs first.
	pick := append([]string{"cherry-pick", "--allow-empty", "--empty=drop"}, commits...)
	if err := owner.run(ctx, nil, io.Discard, pick...); err != nil {
		if owner.succeeds(ctx, "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD") {
			return fmt.Errorf("%w: resolve and run git cherry-pick --continue, "+
				"or run git cherry-pick --abort and chelly handoff send %s for the agent to rebase: %w",
				ErrTakeStopped, rec.id, err)
		}

		return err
	}

	if err := h.printf("took %d commits from %s\n", len(commits), rec.remote); err != nil {
		return err
	}

	if reason := skipUpdate(ctx, owner, rec, opts); reason != "" {
		return h.printf("not updating %s: %s\n", rec.remote, reason)
	}

	return h.Update(ctx, name)
}

// fetched returns the start of the last check and the single ref the last
// fetch stored.
func fetched(ctx context.Context, owner repo, rec record) (string, string, error) {
	refs, err := owner.output(ctx, "for-each-ref", "--format=%(refname)", "refs/remotes/"+rec.remote+"/")
	if err != nil {
		return "", "", err
	}

	base, baseErr := owner.output(ctx, "config", "--get", rec.key(fetchedBaseKey))
	if refs == "" || strings.Contains(refs, "\n") || baseErr != nil {
		return "", "", fmt.Errorf("%w: nothing fetched from %s; run fetch first", ErrHandoff, rec.remote)
	}

	return base, refs, nil
}

// takeCommits returns the commits to apply, oldest first: the fetched range,
// or those of opts.Commits, which must lie in it.
func takeCommits(ctx context.Context, owner repo, rec record, opts TakeOptions) ([]string, error) {
	base, tip, err := fetched(ctx, owner, rec)
	if err != nil {
		return nil, err
	}

	tipID, err := owner.output(ctx, "rev-parse", "--verify", tip+"^{commit}")
	if err != nil {
		return nil, err
	}

	if checked, _ := owner.output(ctx, "config", "--get", rec.key(checkedKey)); checked != tipID && !opts.Force {
		return nil, fmt.Errorf("%w: fix them in the clone and fetch again, or pass --force", ErrUnchecked)
	}

	out, err := owner.output(ctx, "rev-list", "--reverse", base+".."+tipID)
	if err != nil {
		return nil, err
	}

	inRange := strings.Split(out, "\n")
	if len(opts.Commits) == 0 {
		return inRange, nil
	}

	picked := make(map[string]bool, len(opts.Commits))

	for _, commit := range opts.Commits {
		id, err := owner.output(ctx, "rev-parse", "--verify", commit+"^{commit}")
		if err != nil || !slices.Contains(inRange, id) {
			return nil, fmt.Errorf("%w: %s is not among the fetched commits %s..%s", ErrHandoff, commit, base, tip)
		}

		picked[id] = true
	}

	return slices.DeleteFunc(inRange, func(id string) bool { return !picked[id] }), nil
}

// skipUpdate says why the clone should stay: resetting it to a branch the
// commits did not go to, or past commits left out, would drop agent work.
func skipUpdate(ctx context.Context, owner repo, rec record, opts TakeOptions) string {
	switch {
	case opts.NoUpdate:
		return "--no-update"
	case len(opts.Commits) > 0:
		return "only some commits were taken"
	}

	if rec.branch == "" {
		return ""
	}

	if current, _ := owner.output(ctx, "symbolic-ref", "--quiet", "--short", headRef); current != rec.branch {
		return "HEAD is not on " + rec.branch + ", the branch the clone follows"
	}

	return ""
}
