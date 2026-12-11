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
	ghqRoot = "/home/user/ghq"
	nameFix = "fix"
	libPath = "github.com/acme/lib"
	login   = "\u30ed\u30b0\u30a4\u30f3"
)

var errUnknown = errors.New("cannot list containers")

type fixture struct {
	root  string
	fixed string
}

// newFixture returns a handoff root with a notes clone the configuration
// always mounts.
func newFixture(t *testing.T) fixture {
	t.Helper()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	fixt := fixture{root: root, fixed: ""}
	fixt.fixed = fixt.clone(t, "github.com/example/notes/notes")

	return fixt
}

func (f fixture) clone(t *testing.T, path string) string {
	t.Helper()

	clone := filepath.Join(f.root, path)
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	return clone
}

func (f fixture) handoffRoot() session.Root {
	return session.New(f.root, ghqRoot, []string{
		"/nix:/nix:ro",
		"claude-state:/home/user/.claude",
		f.fixed + ":" + ghqRoot + "/github.com/example/notes",
	})
}

func TestCollect_MountsEveryCloneOfTheNameAtItsGhqPath(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	lib := fixt.clone(t, "github.com/acme/lib/fix")
	app := fixt.clone(t, "github.com/example/app/fix")
	deep := fixt.clone(t, "gitlab.com/group/sub/tool/fix")
	fixt.clone(t, "github.com/example/app/other")
	fixt.clone(t, "github.com/acme/lib/fix/deps/fix")

	if err := os.MkdirAll(filepath.Join(fixt.root, "github.com/example/empty/fix"), 0o700); err != nil {
		t.Fatal(err)
	}

	plan, err := fixt.handoffRoot().Collect(nameFix)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	want := []string{
		lib + ":" + ghqRoot + "/github.com/acme/lib",
		app + ":" + ghqRoot + "/github.com/example/app",
		deep + ":" + ghqRoot + "/gitlab.com/group/sub/tool",
	}
	slices.Sort(want)
	slices.Sort(plan.Mounts)

	if !slices.Equal(plan.Mounts, want) {
		t.Errorf("Mounts = %v, want %v", plan.Mounts, want)
	}

	if len(plan.Targets) != len(want) {
		t.Errorf("Targets = %v, want the %d collected clones", plan.Targets, len(want))
	}
}

func TestCollect_ResolvesTheNameToItsID(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	name := login + "/fix"
	clone := fixt.clone(t, "github.com/acme/lib/x-"+hex.EncodeToString([]byte(name)))

	plan, err := fixt.handoffRoot().Collect(name)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	if want := []string{clone + ":" + ghqRoot + "/github.com/acme/lib"}; !slices.Equal(plan.Mounts, want) {
		t.Errorf("Mounts = %v, want %v", plan.Mounts, want)
	}
}

func TestCollect_SkipsProjectsTheConfigurationMounts(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	notes := fixt.clone(t, "github.com/example/notes/fix")
	lib := fixt.clone(t, "github.com/acme/lib/fix")

	plan, err := fixt.handoffRoot().Collect(nameFix)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	if want := []string{lib + ":" + ghqRoot + "/github.com/acme/lib"}; !slices.Equal(plan.Mounts, want) {
		t.Errorf("Mounts = %v, want %v", plan.Mounts, want)
	}

	if !slices.Equal(plan.Skipped, []string{notes}) {
		t.Errorf("Skipped = %v, want %v", plan.Skipped, []string{notes})
	}
}

func TestCollect_DoesNotFollowSymlinksOutOfTheRoot(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	outside := t.TempDir()

	if err := os.MkdirAll(filepath.Join(outside, "acme/lib/fix/.git"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(fixt.root, "github.com/evil")); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(fixt.root, "github.com/acme"), 0o700); err != nil {
		t.Fatal(err)
	}

	err := os.Symlink(filepath.Join(outside, "acme/lib/fix"), filepath.Join(fixt.root, "github.com/acme/fix"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fixt.handoffRoot().Collect(nameFix); !errors.Is(err, session.ErrNoClone) {
		t.Errorf("Collect = %v, want %v", err, session.ErrNoClone)
	}
}

func TestCollect_RejectsUnknownAndMalformedNames(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)

	if _, err := fixt.handoffRoot().Collect("nothing"); !errors.Is(err, session.ErrNoClone) {
		t.Errorf("Collect(nothing) = %v, want %v", err, session.ErrNoClone)
	}

	for _, name := range []string{"", "a\tb"} {
		if _, err := fixt.handoffRoot().Collect(name); !errors.Is(err, handoff.ErrInvalidName) {
			t.Errorf("Collect(%q) = %v, want %v", name, err, handoff.ErrInvalidName)
		}
	}

	missing := session.New(filepath.Join(fixt.root, "missing"), ghqRoot, nil)
	if _, err := missing.Collect(nameFix); !errors.Is(err, session.ErrNoClone) {
		t.Errorf("Collect without a root = %v, want %v", err, session.ErrNoClone)
	}
}

func TestCandidates_ListTheNamesCollectWouldFind(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)

	for _, path := range []string{
		"github.com/acme/lib/fix",
		"github.com/example/app/fix",
		"github.com/acme/lib/x-" + hex.EncodeToString([]byte(login)),
		"github.com/acme/lib/feature",
		"github.com/acme/lib/main",
		"github.com/example/notes/only-notes",
		"repo/lone",
		"github.com/acme/lib/x-666978",
	} {
		fixt.clone(t, path)
	}

	if err := os.MkdirAll(filepath.Join(fixt.root, "github.com/acme/lib/nogit"), 0o700); err != nil {
		t.Fatal(err)
	}

	want := []session.Candidate{
		{Name: "feature", Projects: []string{libPath}},
		{Name: nameFix, Projects: []string{libPath, "github.com/example/app"}},
		{Name: login, Projects: []string{libPath}},
	}

	if got := fixt.handoffRoot().Candidates(""); !slices.EqualFunc(got, want, equalCandidate) {
		t.Errorf("Candidates() = %v, want %v", got, want)
	}

	if got := fixt.handoffRoot().Candidates("f"); !slices.EqualFunc(got, want[:2], equalCandidate) {
		t.Errorf("Candidates(f) = %v, want %v", got, want[:2])
	}

	if got := session.New(filepath.Join(fixt.root, "missing"), ghqRoot, nil).Candidates(""); len(got) != 0 {
		t.Errorf("Candidates without a root = %v, want none", got)
	}
}

func equalCandidate(a, b session.Candidate) bool {
	return a.Name == b.Name && slices.Equal(a.Projects, b.Projects)
}

func TestTarget_IsTheCloneAroundTheDirectory(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	app := fixt.clone(t, "github.com/example/app/fix")
	sub := filepath.Join(app, "sub")

	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}

	handoffRoot := fixt.handoffRoot()

	if got, ok := handoffRoot.Target(sub); !ok || got != app {
		t.Errorf("Target(sub) = %q, %v, want %q", got, ok, app)
	}

	for _, dir := range []string{fixt.fixed, fixt.root, t.TempDir()} {
		if got, ok := handoffRoot.Target(dir); ok {
			t.Errorf("Target(%s) = %q, want no target", dir, got)
		}
	}
}

func TestName_NamesTheSessionAfterWhereItRuns(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	clone := fixt.clone(t, "github.com/acme/lib/x-"+hex.EncodeToString([]byte(login)))
	repo := filepath.Join(t.TempDir(), "app")
	plain := t.TempDir()

	for _, dir := range []string{filepath.Join(clone, "sub"), filepath.Join(repo, ".git"), filepath.Join(repo, "src")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for dir, want := range map[string]string{
		filepath.Join(clone, "sub"): "lib / " + login,
		fixt.fixed:                  "notes / notes",
		filepath.Join(repo, "src"):  "app",
		plain:                       filepath.Base(plain),
	} {
		if got := fixt.handoffRoot().Name(dir); got != want {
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

// runningSources reports sources while left is positive and then nothing, like
// a container the runtime removes after a while.
func runningSources(left int, sources ...string) session.Sources {
	return func(context.Context) ([]string, error) {
		if left <= 0 {
			return nil, nil
		}

		left--

		return sources, nil
	}
}

func TestWaitUntilFree_RefusesClonesAnotherContainerMounts(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	lib := fixt.clone(t, "github.com/acme/lib/fix")
	app := fixt.clone(t, "github.com/example/app/fix")
	sources := runningSources(1, "/nix", "claude-state", fixt.fixed, fixt.root, app+"/sub")

	err := session.WaitUntilFree(t.Context(), sources, []string{lib, app}, 0, time.Millisecond)
	if !errors.Is(err, session.ErrBusy) {
		t.Fatalf("WaitUntilFree = %v, want %v", err, session.ErrBusy)
	}

	if want := session.ErrBusy.Error() + ": " + app; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestWaitUntilFree_WaitsForTheReplacedContainerToStop(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t)
	app := fixt.clone(t, "github.com/example/app/fix")

	err := session.WaitUntilFree(t.Context(), runningSources(2, app), []string{app}, time.Minute, time.Millisecond)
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
