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
	"os"
	"path/filepath"
	"strings"
)

// ErrHandoff is returned when a handoff operation is refused.
var ErrHandoff = errors.New("handoff")

const (
	remotePrefix = "handoff-"
	bundleDir    = "chelly-handoff"
	dirPerm      = 0o755
	headRef      = "HEAD"
	gitConfig    = "config"
)

// Handoffs runs handoff operations for the owner's repository in Dir.
//
// The only state is in the owner's repository: the remote handoff-ID, whose
// URL is the bundle the last fetch received, and its chelly-* settings. The
// clone lives at Root/<ghq path>/ID, recorded in the remote as well, so a
// linked worktree of the same repository reaches the same clone.
type Handoffs struct {
	Root  string
	Dir   string
	Agent Agent
	Out   io.Writer
	Err   io.Writer
}

// record is what the remote of one handoff stores.
type record struct {
	id        string
	remote    string
	bundle    string
	base      string
	branch    string
	workspace string
}

// agentBranch is the branch the clone was created on and update returns to;
// a clone created without a branch uses its ID.
func (r record) agentBranch() string {
	if r.branch != "" {
		return r.branch
	}

	return r.id
}

// printf writes one progress or result line to Out.
func (h *Handoffs) printf(format string, args ...any) error {
	if _, err := fmt.Fprintf(h.Out, format, args...); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}

	return nil
}

func (h *Handoffs) open(ctx context.Context) (repo, error) {
	info, err := os.Stat(h.Root)
	if err != nil || !info.IsDir() {
		return repo{}, fmt.Errorf("%w: workspace root %s is not a directory", ErrHandoff, h.Root)
	}

	return openRepo(ctx, h.Dir)
}

// resolve returns the ID of name, defaulting to the checked out branch.
func resolve(ctx context.Context, owner repo, name string) (string, error) {
	if name == "" {
		branch, err := owner.output(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
		if err != nil {
			return "", fmt.Errorf("%w: check out a named branch first or pass NAME", ErrHandoff)
		}

		name = branch
	}

	return ID(name)
}

func newRecord(owner repo, handoffID string) record {
	return record{
		id:        handoffID,
		remote:    remotePrefix + handoffID,
		bundle:    filepath.Join(owner.gitDir, bundleDir, handoffID+".bundle"),
		base:      "",
		branch:    "",
		workspace: "",
	}
}

// load reads the record of the handoff named name.
func load(ctx context.Context, owner repo, name string) (record, error) {
	handoffID, err := resolve(ctx, owner, name)
	if err != nil {
		return record{}, err
	}

	rec := newRecord(owner, handoffID)

	rec.base, err = owner.output(ctx, "config", "--get", rec.key("chelly-base"))
	if err != nil {
		return record{}, fmt.Errorf("%w: remote %s was not created by chelly handoff", ErrHandoff, rec.remote)
	}

	rec.branch, _ = owner.output(ctx, "config", "--get", rec.key("chelly-branch"))

	rec.workspace, err = owner.output(ctx, "config", "--get", rec.key("chelly-workspace"))
	if err != nil {
		return record{}, err
	}

	return rec, nil
}

func (r record) key(name string) string {
	return "remote." + r.remote + "." + name
}

// deleteRemoteRefs removes every ref the previous fetch left under the remote.
func deleteRemoteRefs(ctx context.Context, owner repo, rec record) error {
	refs, err := owner.output(ctx, "for-each-ref", "--format=delete %(refname)", "refs/remotes/"+rec.remote+"/")
	if err != nil {
		return err
	}

	if refs == "" {
		return nil
	}

	return owner.run(ctx, strings.NewReader(refs+"\n"), io.Discard, "update-ref", "--stdin")
}

// project returns the path of the owner's repository below the ghq root. The
// shared Git directory is used because a linked worktree may live anywhere.
func project(ctx context.Context, owner repo) (string, error) {
	repoPath := strings.TrimSuffix(owner.gitDir, "/")
	if filepath.Base(repoPath) == ".git" {
		repoPath = filepath.Dir(repoPath)
	}

	resolved, err := filepath.EvalSymlinks(repoPath)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", repoPath, err)
	}

	roots, err := ghqRoots(ctx, owner)
	if err != nil {
		return "", err
	}

	for _, root := range roots {
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}

		if rel, ok := strings.CutPrefix(resolved, root+"/"); ok && rel != "" {
			return checkProject(strings.TrimSuffix(rel, ".git"))
		}
	}

	return "", fmt.Errorf("%w: repository %s is not under ghq root (%s)", ErrHandoff, resolved, strings.Join(roots, " "))
}

func ghqRoots(ctx context.Context, owner repo) ([]string, error) {
	out, err := owner.output(ctx, "config", "--path", "--get-all", "ghq.root")
	if err == nil && out != "" {
		return strings.Split(out, "\n"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolving ghq root: %w", err)
	}

	return []string{filepath.Join(home, "ghq")}, nil
}

func checkProject(project string) (string, error) {
	for component := range strings.SplitSeq(project, "/") {
		if !namePattern.MatchString(component) {
			return "", fmt.Errorf("%w: ghq path %q is not usable as a workspace path", ErrHandoff, project)
		}
	}

	return project, nil
}
