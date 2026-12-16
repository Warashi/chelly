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

// Package session decides which agent clones a chelly run mounts and keeps two
// containers from writing to the same clone.
package session

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Warashi/chelly/internal/handoff"
)

var (
	// ErrNoClone is returned when no clone of a handoff can be mounted.
	ErrNoClone = errors.New("no clone")

	// ErrInvalidAlways is returned for a handoff_always entry that is not
	// <ghq path>/<ID>.
	ErrInvalidAlways = errors.New("invalid handoff_always entry")
)

// defaultBranches name the trunk of every repository, so a clone named after one
// does not tell which repositories take part in a handoff.
var defaultBranches = []string{"main", "master"}

// IsDefaultBranch reports whether name is a default branch name that --handoff
// does not collect.
func IsDefaultBranch(name string) bool {
	return slices.Contains(defaultBranches, name)
}

// Clone is a clone of the handoff volume: the handoff ID below the ghq path
// of its project.
type Clone struct {
	Project string
	ID      string
}

// Subpath is where the clone lives in the handoff volume.
func (c Clone) Subpath() string {
	return c.Project + "/" + c.ID
}

// Name is "<repo> / <handoff name>".
func (c Clone) Name() string {
	name, err := handoff.Name(c.ID)
	if err != nil {
		name = c.ID
	}

	return path.Base(c.Project) + " / " + name
}

// Root is the handoff root as the agent sees it, with the clones it found there.
type Root struct {
	root   string
	clones []Clone
}

// Plan is what a session adds to a run.
type Plan struct {
	// Clones are the clones to mount, the always mounted ones first.
	Clones []Clone
	// Targets are the clones the session writes to, as paths below the root;
	// several sessions share the always mounted ones.
	Targets []string
	// Skipped are clones of the handoff whose project is always mounted from
	// another clone.
	Skipped []Clone
	// Collected tells that the session mounts clones of a handoff name.
	Collected bool
}

// New returns the handoff root with the clone paths the agent listed below
// it. A path that is not <root>/<ghq path>/<ID> is no clone a run mounts.
func New(root string, paths []string) Root {
	handoffRoot := Root{root: root, clones: nil}

	for _, clonePath := range paths {
		relative, ok := strings.CutPrefix(clonePath, root+"/")
		if !ok || path.Clean(relative) != relative {
			continue
		}

		project, id := path.Split(relative)
		if project = strings.TrimSuffix(project, "/"); strings.Contains(project, "/") {
			handoffRoot.clones = append(handoffRoot.clones, Clone{Project: project, ID: id})
		}
	}

	return handoffRoot
}

// Plan returns the clones of always, given as <ghq path>/<ID> since a name
// can hold a slash, followed, when collect is set, by every clone of the
// handoff name.
func (w Root) Plan(always []string, name string, collect bool) (Plan, error) {
	plan := Plan{Clones: nil, Targets: nil, Skipped: nil, Collected: false}

	for _, entry := range always {
		clone, err := w.always(entry)
		if err != nil {
			return plan, err
		}

		plan.Clones = append(plan.Clones, clone)
	}

	if !collect {
		return plan, nil
	}

	handoffID, err := handoff.ID(name)
	if err != nil {
		return plan, fmt.Errorf("resolving handoff name: %w", err)
	}

	if !w.collect(&plan, handoffID) {
		return plan, fmt.Errorf("%w named '%s' under %s", ErrNoClone, name, w.root)
	}

	return plan, nil
}

// Candidate is a handoff name and the projects that have a clone of it.
type Candidate struct {
	Name     string
	Projects []string
}

// Candidates returns the handoff names starting with prefix that Plan would
// collect, sorted by name, leaving out the projects of always.
func (w Root) Candidates(prefix string, always []string) []Candidate {
	found := map[string][]string{}

	for _, clone := range w.clones {
		if slices.ContainsFunc(always, func(entry string) bool { return strings.HasPrefix(entry, clone.Project+"/") }) {
			continue
		}

		name, err := handoff.Name(clone.ID)
		if err != nil || !strings.HasPrefix(name, prefix) || IsDefaultBranch(name) {
			continue
		}

		found[name] = append(found[name], clone.Project)
	}

	candidates := make([]Candidate, 0, len(found))
	for name, projects := range found {
		slices.Sort(projects)
		candidates = append(candidates, Candidate{Name: name, Projects: projects})
	}

	slices.SortFunc(candidates, func(a, b Candidate) int { return strings.Compare(a.Name, b.Name) })

	return candidates
}

// collect adds the clones of handoffID to plan, which holds only the always
// mounted ones: one of those is mounted once, and another clone of their
// projects not at all. It reports whether the session has a clone of
// handoffID.
func (w Root) collect(plan *Plan, handoffID string) bool {
	fixed := slices.Clone(plan.Clones)

	for _, clone := range w.clones {
		if clone.ID != handoffID {
			continue
		}

		switch {
		case slices.Contains(fixed, clone):
			plan.Collected = true
		case slices.ContainsFunc(fixed, func(c Clone) bool { return c.Project == clone.Project }):
			plan.Skipped = append(plan.Skipped, clone)
		default:
			plan.Collected = true
			plan.Clones = append(plan.Clones, clone)
			plan.Targets = append(plan.Targets, w.root+"/"+clone.Subpath())
		}
	}

	return plan.Collected
}

func (w Root) always(entry string) (Clone, error) {
	project, handoffID := path.Split(entry)
	project = strings.TrimSuffix(project, "/")

	if !strings.Contains(project, "/") || path.Clean(project) != project {
		return Clone{}, fmt.Errorf("%w %q: want <ghq path>/<ID>", ErrInvalidAlways, entry)
	}

	if _, err := handoff.Name(handoffID); err != nil {
		return Clone{}, fmt.Errorf("%w %q: %w", ErrInvalidAlways, entry, err)
	}

	clone := Clone{Project: project, ID: handoffID}
	if !slices.Contains(w.clones, clone) {
		return clone, fmt.Errorf("%w for handoff_always %q under %s", ErrNoClone, entry, w.root)
	}

	return clone, nil
}
