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
	"maps"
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
// clones of every repository under the handoff root. The clones are
// inspected in a single agent run however many there are, and each owner's
// repository is read with a fixed number of Git commands.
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

	recs := records(ctx, owner)
	ids, byID := listedIDs(recs, clones, filepath.Join(h.Root, proj))
	present := presentCommits(ctx, owner, slices.Collect(maps.Values(byID)))
	entries := make([]Entry, 0, len(ids))

	for _, handoffID := range ids {
		clone, found := byID[handoffID]
		entries = append(entries, describe(owner, proj, handoffID, clone, found, recs, present))
	}

	return entries, nil
}

// listedIDs returns the recorded IDs and those of the clones directly in
// dir, sorted, with the clones by ID.
func listedIDs(recs map[string]record, clones []cloneStatus, dir string) ([]string, map[string]cloneStatus) {
	byID := map[string]cloneStatus{}

	var ids []string

	for handoffID, rec := range recs {
		if rec.base != "" {
			ids = append(ids, handoffID)
		}
	}

	for _, clone := range clones {
		if filepath.Dir(clone.path) != dir {
			continue
		}

		handoffID := filepath.Base(clone.path)
		byID[handoffID] = clone

		if !slices.Contains(ids, handoffID) {
			ids = append(ids, handoffID)
		}
	}

	slices.Sort(ids)

	return ids, byID
}

func (h *Handoffs) listAll(ctx context.Context) ([]Entry, error) {
	clones, err := h.scan(ctx, h.Root)
	if err != nil {
		return nil, err
	}

	roots, err := ghqRoots(ctx, repo{dir: h.Dir, toplevel: "", gitDir: ""})
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0, len(clones))

	for proj, projClones := range byProject(h.Root, clones) {
		entries = append(entries, describeProject(ctx, roots, proj, projClones)...)
	}

	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.ID, b.ID))
	})

	return entries, nil
}

// byProject groups the clones by the ghq path of their directory below root.
func byProject(root string, clones []cloneStatus) map[string][]cloneStatus {
	projects := map[string][]cloneStatus{}

	for _, clone := range clones {
		rel, err := filepath.Rel(root, clone.path)
		if err != nil || !strings.Contains(rel, "/") {
			continue
		}

		proj := filepath.Dir(rel)
		if _, err := checkProject(proj); err != nil {
			continue
		}

		projects[proj] = append(projects[proj], clone)
	}

	return projects
}

// describeProject describes the clones of one project, reading its owner's
// repository once for all of them.
func describeProject(ctx context.Context, roots []string, proj string, clones []cloneStatus) []Entry {
	entries := make([]Entry, 0, len(clones))

	owner, ok := findOwner(ctx, roots, proj)
	if !ok {
		for _, clone := range clones {
			entries = append(entries, orphan(proj, filepath.Base(clone.path), clone))
		}

		return entries
	}

	recs, present := records(ctx, owner), presentCommits(ctx, owner, clones)

	for _, clone := range clones {
		entries = append(entries, describe(owner, proj, filepath.Base(clone.path), clone, true, recs, present))
	}

	return entries
}

// Clones returns the path of every clone below the root in one agent run,
// without inspecting them, for a run to tell which clones it can mount.
func (h *Handoffs) Clones(ctx context.Context) ([]string, error) {
	script, err := composeScript("clones")
	if err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := h.Agent.Run(ctx, script, []string{h.Root}, nil, &out); err != nil {
		return nil, fmt.Errorf("agent listing the clones of %s: %w", h.Root, err)
	}

	var clones []string

	for clone := range strings.SplitSeq(out.String(), "\x00") {
		if clone != "" {
			clones = append(clones, clone)
		}
	}

	return clones, nil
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

// records reads the records of every handoff of owner, by ID, with one Git
// command. A record misses the fields its remote lacks.
func records(ctx context.Context, owner repo) map[string]record {
	// No matching key exits with 1 like an error does; a repository without
	// handoffs is the common case, and one that cannot be read has none.
	out, err := owner.output(ctx, gitConfig, "-z", "--get-regexp", `^remote\.handoff-.*\.chelly-`)
	if err != nil {
		return nil
	}

	recs := map[string]record{}

	for item := range strings.SplitSeq(out, "\x00") {
		key, value, _ := strings.Cut(item, "\n")

		rest, ok := strings.CutPrefix(key, "remote."+remotePrefix)
		if !ok {
			continue
		}

		dot := strings.LastIndex(rest, ".")
		if dot < 0 {
			continue
		}

		handoffID := rest[:dot]

		rec, found := recs[handoffID]
		if !found {
			rec = newRecord(owner, handoffID)
		}

		switch rest[dot+1:] {
		case "chelly-base":
			rec.base = value
		case "chelly-branch":
			rec.branch = value
		case "chelly-workspace":
			rec.clone = value
		}

		recs[handoffID] = rec
	}

	return recs
}

// presentCommits reports which HEADs of the clones are commits in owner,
// with one Git command.
func presentCommits(ctx context.Context, owner repo, clones []cloneStatus) map[string]bool {
	var input strings.Builder

	var heads []string

	for _, clone := range clones {
		if clone.head != "" {
			heads = append(heads, clone.head)
			input.WriteString(clone.head + "^{commit}\n")
		}
	}

	present := map[string]bool{}
	if len(heads) == 0 {
		return present
	}

	var out strings.Builder
	if err := owner.run(ctx, strings.NewReader(input.String()), &out, "cat-file", "--batch-check"); err != nil {
		return present
	}

	for i, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if i < len(heads) && !strings.HasSuffix(line, " missing") && !strings.HasSuffix(line, " ambiguous") {
			present[heads[i]] = true
		}
	}

	return present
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

func describe(
	owner repo, proj, handoffID string, clone cloneStatus, found bool, recs map[string]record, present map[string]bool,
) Entry {
	entry := orphan(proj, handoffID, clone)
	entry.Owner = owner.toplevel

	recordID, err := ID(entry.Name)
	if err != nil {
		return entry
	}

	rec, ok := recs[recordID]
	if !ok || rec.base == "" || rec.clone == "" {
		return entry
	}

	entry.Base, entry.RecordedBranch = rec.base, rec.branch

	if !found {
		entry.Clone, entry.State = rec.clone, StateMissing

		return entry
	}

	switch {
	case clone.dirty != 0:
		entry.State = StateDirty
	case clone.head == rec.base:
		entry.State = StateIdle
	case present[clone.head]:
		entry.State = StateFetched
	default:
		entry.State = StateUnfetched
	}

	return entry
}
