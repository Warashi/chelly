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
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Warashi/chelly/internal/handoff"
)

// ErrNoClone is returned when no clone of a handoff can be mounted.
var ErrNoClone = errors.New("no clone")

// defaultBranches name the trunk of every repository, so a clone named after one
// does not tell which repositories take part in a handoff.
var defaultBranches = []string{"main", "master"}

// IsDefaultBranch reports whether name is a default branch name that --handoff
// does not collect.
func IsDefaultBranch(name string) bool {
	return slices.Contains(defaultBranches, name)
}

// Root is the handoff root as a chelly run sees it.
type Root struct {
	root    string
	ghqRoot string
	fixed   []string
}

// Plan is what a handoff session adds to a run.
type Plan struct {
	// Mounts are host:container specs that show each clone at its ghq path.
	Mounts []string
	// Targets are the clones the session writes to.
	Targets []string
	// Skipped are clones whose project the configuration always mounts.
	Skipped []string
}

// Candidate is a handoff name and the projects that have a clone of it.
type Candidate struct {
	Name     string
	Projects []string
}

// New returns the handoff root whose clones mount under ghqRoot in the
// container. Mount sources inside root are fixed: the configuration always
// mounts them and several sessions share them.
func New(root, ghqRoot string, mounts []string) Root {
	physical, err := filepath.EvalSymlinks(root)
	if err != nil {
		physical = ""
	}

	handoffRoot := Root{root: physical, ghqRoot: ghqRoot, fixed: nil}

	for _, mount := range mounts {
		source, _, _ := strings.Cut(mount, ":")
		if !filepath.IsAbs(source) {
			continue
		}

		if source = resolve(source); handoffRoot.inside(source) {
			handoffRoot.fixed = append(handoffRoot.fixed, source)
		}
	}

	return handoffRoot
}

// Collect returns the mounts of every clone of the handoff NAME.
func (w Root) Collect(name string) (Plan, error) {
	plan := Plan{Mounts: nil, Targets: nil, Skipped: nil}

	handoffID, err := handoff.ID(name)
	if err != nil {
		return plan, fmt.Errorf("resolving handoff name: %w", err)
	}

	if w.root == "" {
		return plan, fmt.Errorf("%w named '%s': the handoff root does not exist", ErrNoClone, name)
	}

	for _, clone := range w.clones() {
		project, ok := w.project(clone)
		if !ok || filepath.Base(clone) != handoffID {
			continue
		}

		if w.isFixedProject(project) {
			plan.Skipped = append(plan.Skipped, clone)

			continue
		}

		plan.Mounts = append(plan.Mounts, clone+":"+w.ghqRoot+"/"+project)
		plan.Targets = append(plan.Targets, clone)
	}

	if len(plan.Mounts) == 0 {
		return plan, fmt.Errorf("%w named '%s' under %s", ErrNoClone, name, w.root)
	}

	return plan, nil
}

// Target returns the clone that contains dir unless the configuration always
// mounts it.
func (w Root) Target(dir string) (string, bool) {
	clone := w.cloneOf(resolve(dir))

	return clone, clone != "" && !slices.Contains(w.fixed, clone)
}

// Candidates returns the handoff names starting with prefix that Collect would
// find, sorted by name.
func (w Root) Candidates(prefix string) []Candidate {
	found := map[string][]string{}

	for _, clone := range w.clones() {
		project, ok := w.project(clone)
		if !ok || w.isFixedProject(project) {
			continue
		}

		name, err := handoff.Name(filepath.Base(clone))
		if err != nil || !strings.HasPrefix(name, prefix) || IsDefaultBranch(name) {
			continue
		}

		found[name] = append(found[name], project)
	}

	candidates := make([]Candidate, 0, len(found))
	for name, projects := range found {
		slices.Sort(projects)
		candidates = append(candidates, Candidate{Name: name, Projects: projects})
	}

	slices.SortFunc(candidates, func(a, b Candidate) int { return strings.Compare(a.Name, b.Name) })

	return candidates
}

// clones lists the first directories with a .git below root, two or more levels
// deep. WalkDir does not follow symlinks, so clones outside root are not found.
func (w Root) clones() []string {
	if w.root == "" {
		return nil
	}

	var clones []string

	_ = filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable directory holds no clone a run could mount
		}

		if !entry.IsDir() {
			return nil
		}

		if entry.Name() == ".git" {
			return filepath.SkipDir
		}

		if strings.Count(strings.TrimPrefix(path, w.root), "/") >= 2 && exists(filepath.Join(path, ".git")) {
			clones = append(clones, path)

			return filepath.SkipDir
		}

		return nil
	})

	return clones
}

// project returns the ghq path of a clone; a ghq path has a host and at least
// one more component.
func (w Root) project(clone string) (string, bool) {
	project := filepath.Dir(strings.TrimPrefix(clone, w.root+"/"))

	return project, strings.Contains(project, "/")
}

func (w Root) isFixedProject(project string) bool {
	prefix := filepath.Join(w.root, project) + "/"

	return slices.ContainsFunc(w.fixed, func(path string) bool { return strings.HasPrefix(path, prefix) })
}

// cloneOf returns the first directory with a .git from the root down to the
// physical path dir, or "" outside the root.
func (w Root) cloneOf(dir string) string {
	if !w.inside(dir) {
		return ""
	}

	path := w.root

	for component := range strings.SplitSeq(strings.TrimPrefix(dir, w.root+"/"), "/") {
		path = filepath.Join(path, component)
		if exists(filepath.Join(path, ".git")) {
			return path
		}
	}

	return ""
}

func (w Root) inside(path string) bool {
	return w.root != "" && strings.HasPrefix(path, w.root+"/")
}

// resolve returns the physical path, or the cleaned path when it does not exist.
func resolve(path string) string {
	if physical, err := filepath.EvalSymlinks(path); err == nil {
		return physical
	}

	return filepath.Clean(path)
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
