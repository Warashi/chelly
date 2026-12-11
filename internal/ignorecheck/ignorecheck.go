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

// Package ignorecheck rejects commits that start tracking paths which the
// owner's trusted ignore rules would have kept out.
//
// The rules come from the BASE commit's .gitignore files and the owner's
// global and info excludes, never from the commits being checked, so an agent
// cannot loosen the check by editing ignore files in its own history.
package ignorecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ErrIntake is returned when the range cannot be checked.
var ErrIntake = errors.New("cannot check history")

// Finding is one newly tracked path that a trusted ignore rule matches.
type Finding struct {
	Commit  string
	Path    string
	Source  string
	Line    string
	Pattern string
}

// String formats the finding on one line with quoted, ASCII-only fields.
func (f Finding) String() string {
	return fmt.Sprintf("ignored addition: commit=%s path=%s source=%s line=%s pattern=%s",
		f.Commit, strconv.QuoteToASCII(f.Path), strconv.QuoteToASCII(f.Source),
		f.Line, strconv.QuoteToASCII(f.Pattern))
}

// Result describes a checked range.
type Result struct {
	Base     string
	Tip      string
	Commits  int
	Findings []Finding
}

// Check inspects every commit of the linear range BASE..TIP read from
// objectRepo (a Git directory) and reports the paths each commit adds that the
// ignore policy of policyRepo (a non-bare checkout) at BASE would ignore.
// Paths added and removed again inside the range are reported too.
func Check(ctx context.Context, objectRepo, policyRepo, base, tip string) (Result, error) {
	if !filepath.IsAbs(objectRepo) || !filepath.IsAbs(policyRepo) {
		return Result{}, fmt.Errorf("%w: repositories must be absolute paths", ErrIntake)
	}

	objects := repo{path: objectRepo, gitDir: true}

	policy, err := policyRoot(ctx, objects, policyRepo)
	if err != nil {
		return Result{}, err
	}

	baseCommit, tipCommit, err := fixedRange(ctx, objects, policy, base, tip)
	if err != nil {
		return Result{}, err
	}

	commits, err := linearCommits(ctx, objects, baseCommit, tipCommit)
	if err != nil {
		return Result{}, err
	}

	rules, err := loadPolicy(ctx, policy, baseCommit)
	if err != nil {
		return Result{}, err
	}

	findings, err := inspectRange(ctx, objects, rules, baseCommit, commits)
	if err != nil {
		return Result{}, err
	}

	return Result{Base: baseCommit, Tip: tipCommit, Commits: len(commits), Findings: findings}, nil
}

func policyRoot(ctx context.Context, objects repo, policyRepo string) (repo, error) {
	if _, err := objects.run(ctx, gitCall(gitRevParse, "--git-dir")); err != nil {
		return repo{}, err
	}

	policy := repo{path: policyRepo, gitDir: false}

	bare, err := policy.run(ctx, gitCall(gitRevParse, "--is-bare-repository"))
	if err != nil {
		return repo{}, err
	}

	if string(bytes.TrimSpace(bare)) != boolFalse {
		return repo{}, fmt.Errorf("%w: policy repository must be a non-bare checkout", ErrIntake)
	}

	root, err := policy.run(ctx, gitCall(gitRevParse, "--show-toplevel"))
	if err != nil {
		return repo{}, err
	}

	if !bytes.HasSuffix(root, []byte("\n")) {
		return repo{}, fmt.Errorf("%w: malformed policy worktree root", ErrIntake)
	}

	return repo{path: string(root[:len(root)-1]), gitDir: false}, nil
}

func fixedRange(ctx context.Context, objects, policy repo, base, tip string) (string, string, error) {
	policyBase, err := fixedCommit(ctx, policy, base, "BASE in policy repository")
	if err != nil {
		return "", "", err
	}

	objectBase, err := fixedCommit(ctx, objects, base, "BASE in object repository")
	if err != nil {
		return "", "", err
	}

	if policyBase != objectBase {
		return "", "", fmt.Errorf("%w: BASE resolves to different commits in policy and object repositories", ErrIntake)
	}

	tipCommit, err := fixedCommit(ctx, objects, tip, "TIP in object repository")
	if err != nil {
		return "", "", err
	}

	return objectBase, tipCommit, nil
}

func fixedCommit(ctx context.Context, target repo, revision, label string) (string, error) {
	out, err := target.run(ctx, gitCall(gitRevParse, "--verify", "--end-of-options", revision+"^{commit}"))
	if err != nil {
		return "", err
	}

	value := string(bytes.TrimSpace(out))
	if value == "" {
		return "", fmt.Errorf("%w: %s did not resolve to a commit", ErrIntake, label)
	}

	return value, nil
}

func linearCommits(ctx context.Context, objects repo, base, tip string) ([]string, error) {
	out, err := objects.run(ctx, gitCall("rev-list", "--reverse", base+".."+tip))
	if err != nil {
		return nil, err
	}

	commits := strings.Fields(string(out))
	if len(commits) == 0 {
		return nil, fmt.Errorf("%w: BASE..TIP is empty or TIP is not a descendant of BASE", ErrIntake)
	}

	previous := base

	for _, commit := range commits {
		parents, err := objects.run(ctx, gitCall("show", "-s", "--format=%P", commit))
		if err != nil {
			return nil, err
		}

		if !slices.Equal(strings.Fields(string(parents)), []string{previous}) {
			return nil, fmt.Errorf(
				"%w: unsupported history at %s: every commit must have exactly the previous commit as parent",
				ErrIntake, commit,
			)
		}

		previous = commit
	}

	if previous != tip {
		return nil, fmt.Errorf("%w: TIP is not the end of a linear BASE..TIP range", ErrIntake)
	}

	return commits, nil
}

func inspectRange(
	ctx context.Context, objects repo, rules policyRules, base string, commits []string,
) ([]Finding, error) {
	scratchRoot, err := os.MkdirTemp("", "chelly-ignorecheck-")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIntake, err)
	}

	defer func() { _ = os.RemoveAll(scratchRoot) }()

	scratch, err := installPolicy(ctx, scratchRoot, rules)
	if err != nil {
		return nil, err
	}

	var findings []Finding

	previous := base

	for _, commit := range commits {
		paths, err := additions(ctx, objects, previous, commit)
		if err != nil {
			return nil, err
		}

		found, err := scratch.inspect(ctx, commit, paths)
		if err != nil {
			return nil, err
		}

		findings = append(findings, found...)
		previous = commit
	}

	return findings, nil
}
