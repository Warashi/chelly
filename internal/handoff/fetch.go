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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Warashi/chelly/internal/ignorecheck"
)

// ErrIgnoredAdditions is returned by Fetch when the fetched commits add paths
// that the owner's ignore rules exclude. The commits are fetched anyway so
// that the owner can review them.
var ErrIgnoredAdditions = errors.New("fetched commits add ignored paths")

const (
	fetchedBaseKey = "chelly-fetched-base"
	checkedKey     = "chelly-checked"
)

// Fetch collects the commits on top of the clone's HEAD into
// refs/remotes/handoff-ID/<branch> and checks the paths they add.
func (h *Handoffs) Fetch(ctx context.Context, name string) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	if err := h.receiveBundle(ctx, owner, rec); err != nil {
		return err
	}

	tip, err := fetchBundle(ctx, owner, rec)
	if err != nil {
		return err
	}

	checked, err := nearestTrustedBase(ctx, owner, rec, tip)
	if err != nil {
		return err
	}

	if err := owner.run(ctx, nil, io.Discard, "config", rec.key(fetchedBaseKey), checked); err != nil {
		return err
	}

	short, _ := owner.output(ctx, "rev-parse", "--short", tip)
	tipName := strings.TrimPrefix(tip, "refs/remotes/")
	_, _ = fmt.Fprintf(h.Out, "fetched %s as %s; review with %s..%s\n", short, tipName, checked, tipName)

	checkErr := h.check(ctx, owner, checked, tip)
	if err := recordChecked(ctx, owner, rec, tip, checkErr == nil); err != nil {
		return err
	}

	return checkErr
}

// recordChecked remembers the tip that passed the check, which Take requires.
func recordChecked(ctx context.Context, owner repo, rec record, tip string, passed bool) error {
	if !passed {
		// --unset fails when the key is absent, which is the wanted state.
		_ = owner.run(ctx, nil, io.Discard, "config", "--unset", rec.key(checkedKey))

		return nil
	}

	tipID, err := owner.output(ctx, "rev-parse", "--verify", tip+"^{commit}")
	if err != nil {
		return err
	}

	return owner.run(ctx, nil, io.Discard, "config", rec.key(checkedKey), tipID)
}

// receiveBundle stores the agent's bundle as the remote's URL, replacing the
// previous one only after it verifies.
func (h *Handoffs) receiveBundle(ctx context.Context, owner repo, rec record) error {
	if err := os.MkdirAll(filepath.Dir(rec.bundle), dirPerm); err != nil {
		return fmt.Errorf("creating bundle directory: %w", err)
	}

	tmp := rec.bundle + ".tmp"

	out, err := os.Create(tmp) //nolint:gosec // path derived from the owner's Git directory
	if err != nil {
		return fmt.Errorf("creating %s: %w", tmp, err)
	}

	runErr := h.runScript(ctx, "fetch", rec.clone, []string{rec.base}, nil, out)

	if err := out.Close(); err != nil && runErr == nil {
		runErr = fmt.Errorf("writing %s: %w", tmp, err)
	}

	if runErr != nil {
		return runErr
	}

	if err := owner.run(ctx, nil, io.Discard, "bundle", "verify", "--quiet", tmp); err != nil {
		return err
	}

	if err := os.Rename(tmp, rec.bundle); err != nil {
		return fmt.Errorf("storing bundle: %w", err)
	}

	return nil
}

// fetchBundle fetches the bundle's single head and returns the ref it is
// stored under. Older refs of the remote are deleted first: a ref left from
// another branch would only mislead, and feat/topic would block feat.
func fetchBundle(ctx context.Context, owner repo, rec record) (string, error) {
	heads, err := owner.output(ctx, "bundle", "list-heads", rec.bundle)
	if err != nil {
		return "", err
	}

	first, _, _ := strings.Cut(heads, "\n")
	_, bundleHead, _ := strings.Cut(first, " ")

	var headName string

	switch {
	case strings.HasPrefix(bundleHead, "refs/heads/") && len(bundleHead) > len("refs/heads/"):
		headName = strings.TrimPrefix(bundleHead, "refs/heads/")
	case bundleHead == headRef:
		headName = rec.agentBranch()
	default:
		return "", fmt.Errorf("%w: unexpected bundle head %q", ErrHandoff, bundleHead)
	}

	if err := deleteRemoteRefs(ctx, owner, rec); err != nil {
		return "", err
	}

	tip := "refs/remotes/" + rec.remote + "/" + headName

	refspec := "+" + bundleHead + ":" + tip
	if err := owner.run(ctx, nil, io.Discard, "fetch", "--quiet", "--no-tags", rec.remote, refspec); err != nil {
		return "", err
	}

	return tip, nil
}

// nearestTrustedBase picks where the check starts. Only the owner's own
// records count (the base and every commit sent): refs in the clone and
// earlier agent commits in the owner's repository are agent-made and would
// let the check be skipped. A rebased agent commit sits right on the nearest
// such ancestor.
func nearestTrustedBase(ctx context.Context, owner repo, rec record, tip string) (string, error) {
	sent, _ := owner.output(ctx, "config", "--get-all", rec.key("chelly-sent"))
	candidates := []string{rec.base}

	if sent != "" {
		candidates = append(candidates, strings.Split(sent, "\n")...)
	}

	best, bestCount := "", -1

	for _, candidate := range candidates {
		if !owner.succeeds(ctx, "merge-base", "--is-ancestor", candidate, tip) {
			continue
		}

		out, err := owner.output(ctx, "rev-list", "--count", candidate+".."+tip)
		if err != nil {
			return "", err
		}

		count, err := strconv.Atoi(out)
		if err != nil {
			return "", fmt.Errorf("counting commits: %w", err)
		}

		if bestCount < 0 || count < bestCount {
			best, bestCount = candidate, count
		}
	}

	if best == "" {
		return "", fmt.Errorf(
			"%w: agent HEAD is on top of neither the base nor what was sent; run send and rebase onto upstream", ErrHandoff,
		)
	}

	if bestCount == 0 {
		return "", fmt.Errorf("%w: agent created no commits on top of what was sent", ErrHandoff)
	}

	return best, nil
}

func (h *Handoffs) check(ctx context.Context, owner repo, base, tip string) error {
	result, err := ignorecheck.Check(ctx, owner.gitDir, owner.toplevel, base, tip)
	if err != nil {
		return fmt.Errorf("checking fetched commits: %w", err)
	}

	out := bufio.NewWriter(h.Out)

	for _, finding := range result.Findings {
		_, _ = fmt.Fprintln(out, finding.String())
	}

	if len(result.Findings) == 0 {
		_, _ = fmt.Fprintf(out, "BASE %s\nTIP %s\ncommits %d\n", result.Base, result.Tip, result.Commits)
	}

	if err := out.Flush(); err != nil {
		return fmt.Errorf("writing check result: %w", err)
	}

	if len(result.Findings) > 0 {
		return ErrIgnoredAdditions
	}

	return nil
}
