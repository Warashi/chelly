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

package session_test

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Warashi/chelly/internal/handoff"
	"github.com/Warashi/chelly/internal/session"
)

const (
	root    = "/handoff"
	nameFix = "fix"
	libPath = "github.com/acme/lib"
	appPath = "github.com/example/app"
	notes   = "github.com/example/notes/notes"
	login   = "\u30ed\u30b0\u30a4\u30f3"
)

var errUnknown = errors.New("cannot list containers")

// newRoot returns the handoff root with the clones at paths below it and a
// notes clone.
func newRoot(paths ...string) session.Root {
	clones := make([]string, 0, 1+len(paths))
	clones = append(clones, root+"/"+notes)

	for _, path := range paths {
		clones = append(clones, root+"/"+path)
	}

	return session.New(root, clones)
}

func clone(project, id string) session.Clone {
	return session.Clone{Project: project, ID: id}
}

func TestPlan_MountsEveryCloneOfTheNameAfterTheAlwaysMountedOnes(t *testing.T) {
	t.Parallel()

	handoffRoot := newRoot(libPath+"/fix", appPath+"/fix", "gitlab.com/group/sub/tool/fix", appPath+"/other")

	plan, err := handoffRoot.Plan([]string{notes}, nameFix, true)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	want := []session.Clone{
		clone("github.com/example/notes", "notes"),
		clone(libPath, nameFix), clone(appPath, nameFix), clone("gitlab.com/group/sub/tool", nameFix),
	}
	if !slices.Equal(plan.Clones, want) || !plan.Collected {
		t.Errorf("Clones = %v, Collected = %v, want %v", plan.Clones, plan.Collected, want)
	}

	wantTargets := []string{
		root + "/" + libPath + "/fix", root + "/" + appPath + "/fix", root + "/gitlab.com/group/sub/tool/fix",
	}
	if !slices.Equal(plan.Targets, wantTargets) {
		t.Errorf("Targets = %v, want %v", plan.Targets, wantTargets)
	}
}

func TestPlan_WithoutCollectingMountsTheAlwaysMountedClones(t *testing.T) {
	t.Parallel()

	plan, err := newRoot(libPath+"/fix").Plan([]string{notes}, "", false)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	if want := []session.Clone{clone("github.com/example/notes", "notes")}; !slices.Equal(plan.Clones, want) ||
		plan.Targets != nil || plan.Collected {
		t.Errorf("Plan = %+v, want only %v", plan, want)
	}

	if plan.Clones[0].Name() != "notes / notes" || plan.Clones[0].Subpath() != notes {
		t.Errorf("Name, Subpath = %q, %q", plan.Clones[0].Name(), plan.Clones[0].Subpath())
	}
}

func TestPlan_TakesTheAlwaysMountedClonesByID(t *testing.T) {
	t.Parallel()

	name := login + "/fix"
	handoffID := "x-" + hex.EncodeToString([]byte(name))

	plan, err := newRoot(libPath+"/"+handoffID).Plan([]string{libPath + "/" + handoffID}, "", false)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	if want := []session.Clone{clone(libPath, handoffID)}; !slices.Equal(plan.Clones, want) {
		t.Errorf("Clones = %v, want %v", plan.Clones, want)
	}

	if got := plan.Clones[0].Name(); got != "lib / "+name {
		t.Errorf("Name = %q, want the handoff name", got)
	}
}

func TestPlan_SkipsTheProjectsOfTheAlwaysMountedClones(t *testing.T) {
	t.Parallel()

	handoffRoot := newRoot("github.com/example/notes/fix", libPath+"/fix", "github.com/example/notes/other/notes")

	plan, err := handoffRoot.Plan([]string{notes}, nameFix, true)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	want := []session.Clone{clone("github.com/example/notes", "notes"), clone(libPath, nameFix)}
	if !slices.Equal(plan.Clones, want) {
		t.Errorf("Clones = %v, want %v", plan.Clones, want)
	}

	if skipped := []session.Clone{clone("github.com/example/notes", nameFix)}; !slices.Equal(plan.Skipped, skipped) {
		t.Errorf("Skipped = %v, want %v", plan.Skipped, skipped)
	}
}

func TestPlan_RefusesAHandoffWhoseClonesAreAllSkipped(t *testing.T) {
	t.Parallel()

	plan, err := newRoot("github.com/example/notes/fix").Plan([]string{notes}, nameFix, true)
	if !errors.Is(err, session.ErrNoClone) {
		t.Errorf("Plan = %+v, %v, want %v", plan, err, session.ErrNoClone)
	}
}

func TestPlan_AHandoffOfTheAlwaysMountedCloneMountsItOnce(t *testing.T) {
	t.Parallel()

	plan, err := newRoot().Plan([]string{notes}, "notes", true)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}

	if len(plan.Clones) != 1 || plan.Targets != nil || !plan.Collected {
		t.Errorf("Plan = %+v, want the notes clone once, written by other sessions too", plan)
	}
}

func TestPlan_RejectsUnknownAndMalformedNames(t *testing.T) {
	t.Parallel()

	handoffRoot := newRoot(libPath+"/fix", "lone/fix", "github.com/acme/../fix")

	for _, name := range []string{"nothing", "lone"} {
		if _, err := handoffRoot.Plan(nil, name, true); !errors.Is(err, session.ErrNoClone) {
			t.Errorf("Plan(%s) = %v, want %v", name, err, session.ErrNoClone)
		}
	}

	for _, name := range []string{"", "a\tb"} {
		if _, err := handoffRoot.Plan(nil, name, true); !errors.Is(err, handoff.ErrInvalidName) {
			t.Errorf("Plan(%q) = %v, want %v", name, err, handoff.ErrInvalidName)
		}
	}

	if _, err := handoffRoot.Plan([]string{libPath + "/other"}, "", false); !errors.Is(err, session.ErrNoClone) {
		t.Errorf("Plan with a missing always clone = %v, want %v", err, session.ErrNoClone)
	}

	malformed := []string{"notes", "lone/fix", "github.com/acme/../lib/fix", libPath + "/", libPath + "/x-6d61696e"}
	for _, entry := range malformed {
		if _, err := handoffRoot.Plan([]string{entry}, "", false); !errors.Is(err, session.ErrInvalidAlways) {
			t.Errorf("Plan with always %q = %v, want %v", entry, err, session.ErrInvalidAlways)
		}
	}
}

func TestCandidates_ListTheNamesPlanWouldCollect(t *testing.T) {
	t.Parallel()

	handoffRoot := newRoot(
		libPath+"/fix",
		appPath+"/fix",
		libPath+"/x-"+hex.EncodeToString([]byte(login)),
		libPath+"/feature",
		libPath+"/main",
		"github.com/example/notes/only-notes",
		"repo/lone",
		libPath+"/x-666978",
	)

	want := []session.Candidate{
		{Name: "feature", Projects: []string{libPath}},
		{Name: nameFix, Projects: []string{libPath, appPath}},
		{Name: login, Projects: []string{libPath}},
	}

	if got := handoffRoot.Candidates("", []string{notes}); !slices.EqualFunc(got, want, equalCandidate) {
		t.Errorf("Candidates() = %v, want %v", got, want)
	}

	if got := handoffRoot.Candidates("f", []string{notes}); !slices.EqualFunc(got, want[:2], equalCandidate) {
		t.Errorf("Candidates(f) = %v, want %v", got, want[:2])
	}
}

func equalCandidate(a, b session.Candidate) bool {
	return a.Name == b.Name && slices.Equal(a.Projects, b.Projects)
}

func TestName_NamesTheSessionAfterWhereItRuns(t *testing.T) {
	t.Parallel()

	repo := filepath.Join(t.TempDir(), "app")
	plain := t.TempDir()

	for _, dir := range []string{filepath.Join(repo, ".git"), filepath.Join(repo, "src")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for dir, want := range map[string]string{filepath.Join(repo, "src"): "app", plain: filepath.Base(plain)} {
		if got := session.Name(dir); got != want {
			t.Errorf("Name(%s) = %q, want %q", dir, got, want)
		}
	}
}

func TestIsDefaultBranch(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{"main": true, "master": true, nameFix: false} {
		if got := session.IsDefaultBranch(name); got != want {
			t.Errorf("IsDefaultBranch(%q) = %v, want %v", name, got, want)
		}
	}
}

// runningClones reports clones while left is positive and then nothing, like
// a container the runtime removes after a while.
func runningClones(left int, clones ...string) session.InUse {
	return func(context.Context) ([]string, error) {
		if left <= 0 {
			return nil, nil
		}

		left--

		return clones, nil
	}
}

func TestWaitUntilFree_RefusesClonesAnotherContainerWritesTo(t *testing.T) {
	t.Parallel()

	lib := root + "/" + libPath + "/fix"
	app := root + "/" + appPath + "/fix"
	inUse := runningClones(1, root+"/"+notes, lib+"/sub", app)

	err := session.WaitUntilFree(t.Context(), inUse, []string{lib, app}, 0, time.Millisecond)
	if !errors.Is(err, session.ErrBusy) {
		t.Fatalf("WaitUntilFree = %v, want %v", err, session.ErrBusy)
	}

	if want := session.ErrBusy.Error() + ": " + app; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestWaitUntilFree_WaitsForTheReplacedContainerToStop(t *testing.T) {
	t.Parallel()

	app := root + "/" + appPath + "/fix"

	err := session.WaitUntilFree(t.Context(), runningClones(2, app), []string{app}, time.Minute, time.Millisecond)
	if err != nil {
		t.Errorf("WaitUntilFree = %v, want nil", err)
	}
}

func TestWaitUntilFree_FailsWhenRunningContainersAreUnknown(t *testing.T) {
	t.Parallel()

	failing := func(context.Context) ([]string, error) { return nil, errUnknown }

	if err := session.WaitUntilFree(t.Context(), failing, []string{"/clone"}, 0, 0); !errors.Is(err, errUnknown) {
		t.Errorf("WaitUntilFree = %v, want %v", err, errUnknown)
	}

	if err := session.WaitUntilFree(t.Context(), failing, nil, 0, 0); err != nil {
		t.Errorf("WaitUntilFree without targets = %v, want nil", err)
	}
}
