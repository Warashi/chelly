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
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// State summarizes what a handoff needs next.
type State string

const (
	// StateIdle means the clone has no commits on top of the base.
	StateIdle State = "idle"
	// StateUnfetched means the clone's HEAD is not in the owner's repository.
	StateUnfetched State = "unfetched"
	// StateFetched means the clone's HEAD has been fetched.
	StateFetched State = "fetched"
	// StateDirty means the clone has uncommitted changes.
	StateDirty State = "dirty"
	// StateMissing means the owner's repository records a clone that is gone.
	StateMissing State = "missing"
	// StateOrphan means a clone has no record in an owner's repository.
	StateOrphan State = "orphan"
)

// Entry is one handoff as List reports it.
type Entry struct {
	Repo           string `json:"repo"`
	Owner          string `json:"owner"`
	Name           string `json:"name"`
	ID             string `json:"id"`
	Clone          string `json:"clone"`
	State          State  `json:"state"`
	Head           string `json:"head"`
	Branch         string `json:"branch"`
	Dirty          int    `json:"dirty"`
	Base           string `json:"base"`
	RecordedBranch string `json:"recordedBranch"`
}

// cloneStatus is one line of the scan script.
type cloneStatus struct {
	path   string
	head   string
	branch string
	dirty  int
}

const scanFields = 4

// List returns the handoffs of the owner's repository, or with all the
// clones of every repository under the workspace root. The clones are
// inspected in a single agent run however many there are.
func (h *Handoffs) List(ctx context.Context, all bool) ([]Entry, error) {
	if all {
		return h.listAll(ctx)
	}

	owner, err := h.open(ctx)
	if err != nil {
		return nil, err
	}

	proj, err := project(ctx, owner)
	if err != nil {
		return nil, err
	}

	clones, err := h.scan(ctx, filepath.Join(h.Root, proj))
	if err != nil {
		return nil, err
	}

	ids := recordedIDs(ctx, owner)
	byID := map[string]cloneStatus{}

	for _, clone := range clones {
		if filepath.Dir(clone.path) != filepath.Join(h.Root, proj) {
			continue
		}

		handoffID := filepath.Base(clone.path)
		byID[handoffID] = clone

		if !slices.Contains(ids, handoffID) {
			ids = append(ids, handoffID)
		}
	}

	slices.Sort(ids)

	entries := make([]Entry, 0, len(ids))

	for _, handoffID := range ids {
		clone, found := byID[handoffID]
		entries = append(entries, describe(ctx, owner, proj, handoffID, clone, found))
	}

	return entries, nil
}

func (h *Handoffs) listAll(ctx context.Context) ([]Entry, error) {
	info, err := os.Stat(h.Root)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("%w: workspace root %s is not a directory", ErrHandoff, h.Root)
	}

	clones, err := h.scan(ctx, h.Root)
	if err != nil {
		return nil, err
	}

	roots, err := ghqRoots(ctx, repo{dir: h.Dir, toplevel: "", gitDir: ""})
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0, len(clones))

	for _, clone := range clones {
		rel, err := filepath.Rel(h.Root, clone.path)
		if err != nil || !strings.Contains(rel, "/") {
			continue
		}

		proj, handoffID := filepath.Dir(rel), filepath.Base(rel)
		if _, err := checkProject(proj); err != nil {
			continue
		}

		owner, ok := findOwner(ctx, roots, proj)
		if !ok {
			entries = append(entries, orphan(proj, handoffID, clone))

			continue
		}

		entries = append(entries, describe(ctx, owner, proj, handoffID, clone, true))
	}

	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.ID, b.ID))
	})

	return entries, nil
}

func (h *Handoffs) scan(ctx context.Context, dir string) ([]cloneStatus, error) {
	script, err := composeScript("git-env", "scan")
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := h.Agent.Run(ctx, script, []string{h.Root, dir}, nil, &out); err != nil {
		return nil, fmt.Errorf("agent scan of %s: %w", dir, err)
	}

	var clones []cloneStatus

	for line := range strings.SplitSeq(strings.TrimSuffix(out.String(), "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != scanFields {
			continue
		}

		dirty, err := strconv.Atoi(strings.TrimSpace(fields[3]))
		if err != nil {
			continue
		}

		clones = append(clones, cloneStatus{path: fields[0], head: fields[1], branch: fields[2], dirty: dirty})
	}

	return clones, nil
}

// recordedIDs returns the IDs of every remote created by handoff create.
func recordedIDs(ctx context.Context, owner repo) []string {
	// No matching key exits with 1 like an error does; a repository without
	// handoffs is the common case, and one that cannot be read has none.
	out, err := owner.output(ctx, gitConfig, "--name-only", "--get-regexp", `^remote\.handoff-.*\.chelly-base$`)
	if err != nil || out == "" {
		return nil
	}

	var ids []string

	for key := range strings.SplitSeq(out, "\n") {
		key = strings.TrimPrefix(key, "remote."+remotePrefix)
		ids = append(ids, strings.TrimSuffix(key, ".chelly-base"))
	}

	return ids
}

func findOwner(ctx context.Context, roots []string, proj string) (repo, bool) {
	for _, root := range roots {
		owner, err := openRepo(ctx, filepath.Join(root, proj))
		if err == nil {
			return owner, true
		}
	}

	return repo{dir: "", toplevel: "", gitDir: ""}, false
}

func orphan(proj, handoffID string, clone cloneStatus) Entry {
	name, err := Name(handoffID)
	if err != nil {
		name = handoffID
	}

	return Entry{
		Repo: proj, Owner: "", Name: name, ID: handoffID, Clone: clone.path, State: StateOrphan,
		Head: clone.head, Branch: clone.branch, Dirty: clone.dirty, Base: "", RecordedBranch: "",
	}
}

func describe(ctx context.Context, owner repo, proj, handoffID string, clone cloneStatus, found bool) Entry {
	entry := orphan(proj, handoffID, clone)
	entry.Owner = owner.toplevel

	rec, err := load(ctx, owner, entry.Name)
	if err != nil {
		return entry
	}

	entry.Base, entry.RecordedBranch = rec.base, rec.branch

	if !found {
		entry.Clone, entry.State = rec.workspace, StateMissing

		return entry
	}

	switch {
	case clone.dirty != 0:
		entry.State = StateDirty
	case clone.head == rec.base:
		entry.State = StateIdle
	case owner.succeeds(ctx, "cat-file", "-e", clone.head+"^{commit}"):
		entry.State = StateFetched
	default:
		entry.State = StateUnfetched
	}

	return entry
}
