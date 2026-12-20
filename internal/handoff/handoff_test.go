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

package handoff_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Warashi/chelly/internal/handoff"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "handoff-home-")
	if err != nil {
		panic(err)
	}

	// git commit runs the hooks with GIT_INDEX_FILE set, which would point the
	// git of the tests at an index of another repository.
	for _, name := range []string{"GIT_INDEX_FILE", "GIT_DIR", "GIT_WORK_TREE"} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}

	for name, value := range map[string]string{
		"HOME":                home,
		"XDG_CONFIG_HOME":     filepath.Join(home, ".config"),
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Test",
		"GIT_AUTHOR_EMAIL":    "test@example.invalid",
		"GIT_COMMITTER_NAME":  "Test",
		"GIT_COMMITTER_EMAIL": "test@example.invalid",
	} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}

	code := m.Run()

	_ = os.RemoveAll(home)

	os.Exit(code)
}

// localAgent runs agent scripts with the host's bash, standing in for the
// container. It records whether any script was given a non-nil stdin.
type localAgent struct {
	root string
}

func (a localAgent) Run(ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer) error {
	//nolint:gosec // test agent running the embedded scripts
	cmd := exec.CommandContext(ctx, "bash", append([]string{"-euc", script, "bash"}, args...)...)
	cmd.Dir = a.root
	cmd.Stdin = stdin
	cmd.Stdout = stdout

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, stderr.String())
	}

	return nil
}

type env struct {
	t     *testing.T
	root  string
	owner string
	out   bytes.Buffer
}

const (
	testName  = "topic"
	mainRef   = "main"
	remote    = "handoff-" + testName
	agentFile = "agent.txt"
	agentWork = "work\n"
	ownerWork = "owner\n"
)

func newEnv(t *testing.T) *env {
	t.Helper()

	tmp := t.TempDir()
	testEnv := &env{
		t:     t,
		root:  filepath.Join(tmp, "handoff"),
		owner: filepath.Join(tmp, "ghq", "example.com", "o", "repo"),
		out:   bytes.Buffer{},
	}

	if err := os.MkdirAll(testEnv.root, 0o700); err != nil {
		t.Fatal(err)
	}

	testEnv.git(tmp, "init", "-q", "-b", mainRef, testEnv.owner)
	testEnv.git(testEnv.owner, "config", "ghq.root", filepath.Join(tmp, "ghq"))
	testEnv.git(testEnv.owner, "config", "commit.gpgSign", "false")
	testEnv.commit(testEnv.owner, map[string]string{"README": "base\n", ".gitignore": "*.log\n"})

	return testEnv
}

func (e *env) handoffs() *handoff.Handoffs {
	return &handoff.Handoffs{
		Root: e.root, Dir: e.owner, Agent: localAgent{root: e.root}, Out: &e.out, Err: io.Discard,
	}
}

func (e *env) clone() string {
	return filepath.Join(e.root, "example.com", "o", "repo", testName)
}

func (e *env) git(dir string, args ...string) string {
	e.t.Helper()

	//nolint:gosec // test helper running git on test-owned repositories
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func (e *env) commit(dir string, files map[string]string) string {
	e.t.Helper()

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			e.t.Fatal(err)
		}

		e.git(dir, "add", "-f", "--", name)
	}

	e.git(dir, "-c", "commit.gpgSign=false", "commit", "-q", "-m", "change")

	return e.git(dir, "rev-parse", "HEAD")
}

func (e *env) create() {
	e.t.Helper()

	if err := e.handoffs().Create(context.Background(), testName, ""); err != nil {
		e.t.Fatalf("Create: %v", err)
	}
}

func (e *env) createOnBranch() {
	e.t.Helper()
	e.git(e.owner, "switch", "-q", "-c", testName)
	e.create()
}

func TestCreateClonesHEADAndRecordsTheRemote(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	base := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	testEnv.createOnBranch()

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != base {
		t.Errorf("clone HEAD = %s, want %s", got, base)
	}

	if got := testEnv.git(testEnv.clone(), "symbolic-ref", "--short", "HEAD"); got != testName {
		t.Errorf("clone branch = %s, want %s", got, testName)
	}

	for key, want := range map[string]string{
		"chelly-base": base, "chelly-branch": testName, "chelly-workspace": testEnv.clone(),
	} {
		if got := testEnv.git(testEnv.owner, "config", "remote."+remote+"."+key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	if got := strings.TrimSpace(testEnv.out.String()); got != testEnv.clone() {
		t.Errorf("output = %q, want the clone path", got)
	}

	if err := testEnv.handoffs().Create(context.Background(), testName, ""); !errors.Is(err, handoff.ErrHandoff) {
		t.Errorf("second Create error = %v, want ErrHandoff", err)
	}
}

func TestCreateRefusesAnExistingEmptyDirectory(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)

	if err := os.MkdirAll(testEnv.clone(), 0o750); err != nil {
		t.Fatal(err)
	}

	err := testEnv.handoffs().Create(context.Background(), testName, "")
	if err == nil || !strings.Contains(err.Error(), "clone already exists") {
		t.Errorf("Create error = %v, want the clone refused as existing", err)
	}
}

func TestCreateFromCommitLeavesHEADAlone(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	base := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	testEnv.commit(testEnv.owner, map[string]string{"later": "x"})

	if err := testEnv.handoffs().Create(context.Background(), testName, base); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != base {
		t.Errorf("clone HEAD = %s, want %s", got, base)
	}

	if got := testEnv.git(testEnv.owner, "for-each-ref", "refs/chelly-handoff/"); got != "" {
		t.Errorf("temporary ref left behind: %s", got)
	}
}

func TestCreateRefusesRepositoriesOutsideGhq(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.git(testEnv.owner, "config", "ghq.root", t.TempDir())

	err := testEnv.handoffs().Create(context.Background(), testName, "")
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "ghq") {
		t.Errorf("Create error = %v, want a ghq root refusal", err)
	}
}

func TestFetchCollectsAgentCommitsAndChecksThem(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	tip := testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v\n%s", err, testEnv.out.String())
	}

	if got := testEnv.git(testEnv.owner, "rev-parse", remote+"/"+testName); got != tip {
		t.Errorf("fetched tip = %s, want %s", got, tip)
	}

	if !strings.Contains(testEnv.out.String(), "commits 1") {
		t.Errorf("output = %q, want the check summary", testEnv.out.String())
	}
}

func TestFetchReportsIgnoredAdditions(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.clone(), map[string]string{"debug.log": "x"})

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if !errors.Is(err, handoff.ErrIgnoredAdditions) {
		t.Fatalf("Fetch error = %v, want ErrIgnoredAdditions", err)
	}

	if !strings.Contains(testEnv.out.String(), "debug.log") {
		t.Errorf("output = %q, want the finding", testEnv.out.String())
	}
}

func TestFetchFollowsTheBranchTheAgentCreated(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.git(testEnv.clone(), "switch", "-q", "-c", "feat/topic")
	tip := testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "rev-parse", remote+"/feat/topic"); got != tip {
		t.Errorf("fetched tip = %s, want %s", got, tip)
	}

	// The next fetch from another branch replaces the stale ref; feat would
	// collide with feat/topic if it stayed.
	testEnv.git(testEnv.clone(), "branch", "-m", "feat")
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: "more\n"})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("second Fetch: %v", err)
	}

	if refs := testEnv.git(testEnv.owner, "for-each-ref", "--format=%(refname)", "refs/remotes/"+remote+"/"); refs !=
		"refs/remotes/"+remote+"/feat" {
		t.Errorf("remote refs = %q, want only feat", refs)
	}
}

func TestUpdateMovesTheCloneToTheOwnerTip(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.git(testEnv.clone(), "switch", "-q", "-c", "agent-branch")
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Update(context.Background(), testName); !errors.Is(err, handoff.ErrHandoff) {
		t.Fatalf("Update before fetch error = %v, want ErrHandoff", err)
	}

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	testEnv.git(testEnv.owner, "-c", "commit.gpgSign=false", "cherry-pick", remote+"/agent-branch")
	tip := testEnv.git(testEnv.owner, "rev-parse", "HEAD")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != tip {
		t.Errorf("clone HEAD = %s, want %s", got, tip)
	}

	if got := testEnv.git(testEnv.clone(), "branch", "--format=%(refname:short)"); got != testName {
		t.Errorf("clone branches = %q, want only %s", got, testName)
	}

	if got := testEnv.git(testEnv.owner, "config", "remote."+remote+".chelly-base"); got != tip {
		t.Errorf("chelly-base = %s, want %s", got, tip)
	}
}

func (e *env) take(opts handoff.TakeOptions) error {
	return e.handoffs().Take(context.Background(), testName, opts) //nolint:wrapcheck // tests inspect the error itself
}

func takeOptions(commits ...string) handoff.TakeOptions {
	return handoff.TakeOptions{Commits: commits, Force: false, NoUpdate: false}
}

// fetchTwo makes the owner and the agent diverge and fetches two agent
// commits, returning them oldest first.
func (e *env) fetchTwo() []string {
	e.t.Helper()
	e.createOnBranch()
	e.commit(e.owner, map[string]string{"owner.txt": ownerWork})

	first := e.commit(e.clone(), map[string]string{agentFile: agentWork})
	second := e.commit(e.clone(), map[string]string{"second.txt": "second\n"})

	if err := e.handoffs().Fetch(context.Background(), testName); err != nil {
		e.t.Fatalf("Fetch: %v\n%s", err, e.out.String())
	}

	return []string{first, second}
}

func TestTakeAppliesTheFetchedCommitsAndUpdatesTheClone(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	agentCommits := testEnv.fetchTwo()
	ownerTip := testEnv.git(testEnv.owner, "rev-parse", "HEAD")

	commits, err := testEnv.handoffs().Range(context.Background(), testName)
	if err != nil || testEnv.git(testEnv.owner, "rev-list", "--count", commits) != "2" {
		t.Fatalf("Range = %q, %v, want the two fetched commits", commits, err)
	}

	if err := testEnv.take(takeOptions()); err != nil {
		t.Fatalf("Take: %v\n%s", err, testEnv.out.String())
	}

	head := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	if head == agentCommits[1] || testEnv.git(testEnv.owner, "rev-parse", "HEAD~2") != ownerTip {
		t.Errorf("owner history does not have the agent commits recreated on %s", ownerTip)
	}

	if got := testEnv.git(testEnv.owner, "show", "HEAD:second.txt"); got != "second" {
		t.Errorf("second.txt = %q, want the agent's content", got)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != head {
		t.Errorf("clone HEAD = %s, want the updated tip %s", got, head)
	}
}

func TestTakeRefusesUncheckedCommitsUnlessForced(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	agentTip := testEnv.commit(testEnv.clone(), map[string]string{"debug.log": "x"})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); !errors.Is(err, handoff.ErrIgnoredAdditions) {
		t.Fatalf("Fetch error = %v, want ErrIgnoredAdditions", err)
	}

	if err := testEnv.take(takeOptions()); !errors.Is(
		err, handoff.ErrUnchecked,
	) {
		t.Fatalf("Take error = %v, want ErrUnchecked", err)
	}

	err := testEnv.take(handoff.TakeOptions{Commits: nil, Force: true, NoUpdate: true})
	if err != nil {
		t.Fatalf("Take --force: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "show", "HEAD:debug.log"); got != "x" {
		t.Errorf("debug.log = %q, want it taken", got)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != agentTip {
		t.Errorf("clone HEAD = %s, want it left at %s", got, agentTip)
	}
}

func TestTakeLeavesAConflictInProgress(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.owner, map[string]string{agentFile: ownerWork})
	agentTip := testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	err := testEnv.take(takeOptions())
	if !errors.Is(err, handoff.ErrTakeStopped) || !strings.Contains(err.Error(), "send "+testName) {
		t.Fatalf("Take error = %v, want ErrTakeStopped suggesting send", err)
	}

	testEnv.git(testEnv.owner, "rev-parse", "--verify", "CHERRY_PICK_HEAD")

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != agentTip {
		t.Errorf("clone HEAD = %s, want it left at %s", got, agentTip)
	}
}

func TestTakeSomeCommitsKeepsTheCloneAndSkipsThemLater(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	agentCommits := testEnv.fetchTwo()
	ownerBase := testEnv.git(testEnv.owner, "rev-parse", "HEAD~1")

	err := testEnv.take(takeOptions(ownerBase))
	if !errors.Is(err, handoff.ErrHandoff) {
		t.Fatalf("Take of a commit outside the range = %v, want ErrHandoff", err)
	}

	only := takeOptions(agentCommits[1])
	if err := testEnv.take(only); err != nil {
		t.Fatalf("Take of one commit: %v", err)
	}

	if testEnv.git(testEnv.owner, "ls-tree", "--name-only", "HEAD", agentFile) != "" ||
		testEnv.git(testEnv.owner, "ls-tree", "--name-only", "HEAD", "second.txt") == "" {
		t.Error("Take applied other commits than the selected one")
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != agentCommits[1] {
		t.Errorf("clone HEAD = %s, want it left at %s", got, agentCommits[1])
	}

	if err := testEnv.take(takeOptions()); err != nil {
		t.Fatalf("Take of the rest: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "rev-list", "--count", "HEAD~2.."); got != "2" ||
		testEnv.git(testEnv.owner, "ls-tree", "--name-only", "HEAD", agentFile) == "" {
		t.Errorf("Take of the rest left %s commits, want the taken one skipped and the other added", got)
	}
}

func TestTakeOnAnotherBranchKeepsTheClone(t *testing.T) {
	t.Parallel()

	elsewhere := newEnv(t)
	elsewhereCommits := elsewhere.fetchTwo()
	elsewhere.git(elsewhere.owner, "switch", "-q", "-c", "elsewhere")

	if err := elsewhere.take(takeOptions()); err != nil {
		t.Fatalf("Take on another branch: %v", err)
	}

	if got := elsewhere.git(elsewhere.clone(), "rev-parse", "HEAD"); got != elsewhereCommits[1] {
		t.Errorf("clone HEAD = %s, want it left at %s", got, elsewhereCommits[1])
	}

	if !strings.Contains(elsewhere.out.String(), "not updating") {
		t.Errorf("output = %q, want the reason the clone stayed", elsewhere.out.String())
	}
}

func TestCreateFromPullRequestFetchesItsHeadFromItsURL(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	upstream := filepath.Join(t.TempDir(), "upstream")
	testEnv.git(testEnv.owner, "clone", "-q", testEnv.owner, upstream)
	head := testEnv.commit(upstream, map[string]string{"pr.txt": "pr\n"})
	testEnv.git(upstream, "update-ref", "refs/pull/12/head", head)

	fakeGH := filepath.Join(t.TempDir(), "gh")
	script := "#!/bin/sh\n[ \"$*\" = 'pr view 12 --json headRefOid,url' ] || exit 3\n" +
		"echo warning >&2\n" +
		"printf '{\"headRefOid\":\"" + head + "\",\"url\":\"" + upstream + "/pull/12\"}'\n"

	if err := os.WriteFile(fakeGH, []byte(script), 0o700); err != nil { //nolint:gosec // executable test script
		t.Fatal(err)
	}

	got, name, err := testEnv.handoffs().FetchPullRequest(context.Background(), fakeGH, 12)
	if err != nil || got != head || name != "upstream-pr-12" {
		t.Fatalf("FetchPullRequest = %q, %q, %v, want %s named upstream-pr-12", got, name, err, head)
	}

	testEnv.git(testEnv.owner, "cat-file", "-e", head+"^{commit}")

	_, _, err = testEnv.handoffs().FetchPullRequest(context.Background(), fakeGH, 13)
	if !errors.Is(err, handoff.ErrHandoff) {
		t.Errorf("FetchPullRequest of a failing gh = %v, want ErrHandoff", err)
	}
}

func TestSendDeliversOwnerRefsAndFetchChecksFromThem(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})
	sent := testEnv.commit(testEnv.owner, map[string]string{"owner.txt": "owner\n"})

	if err := testEnv.handoffs().Send(context.Background(), testName, nil); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "upstream/"+testName); got != sent {
		t.Errorf("upstream = %s, want %s", got, sent)
	}

	testEnv.git(testEnv.clone(), "-c", "commit.gpgSign=false", "rebase", "-q", "upstream/"+testName)

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "config", "remote."+remote+".chelly-fetched-base"); got != sent {
		t.Errorf("chelly-fetched-base = %s, want the sent commit %s", got, sent)
	}

	err := testEnv.handoffs().Send(context.Background(), testName, []string{remote + "/" + testName})
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "uncollected") {
		t.Errorf("Send of a handoff ref error = %v, want a refusal", err)
	}
}

func TestRemoveRefusesUncollectedWorkUnlessForced(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Remove(context.Background(), testName, false); !errors.Is(err, handoff.ErrHandoff) {
		t.Fatalf("Remove error = %v, want ErrHandoff", err)
	}

	if err := testEnv.handoffs().Remove(context.Background(), testName, true); err != nil {
		t.Fatalf("Remove --force: %v", err)
	}

	if _, err := os.Stat(filepath.Join(testEnv.root, "example.com")); !os.IsNotExist(err) {
		t.Errorf("empty parents of the clone were left: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "remote"); got != "" {
		t.Errorf("remotes = %q, want none", got)
	}
}

func TestWherePrintsTheProjectDirectory(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)

	if err := testEnv.handoffs().Where(context.Background()); err != nil {
		t.Fatalf("Where: %v", err)
	}

	want := filepath.Join(testEnv.root, "example.com", "o", "repo")
	if got := strings.TrimSpace(testEnv.out.String()); got != want {
		t.Errorf("Where = %q, want %q", got, want)
	}
}

// listedStates are the states of the handoffs of listFixture.
var listedStates = map[string]handoff.State{
	"fetched": handoff.StateFetched, "idle": handoff.StateIdle, "unfetched": handoff.StateUnfetched,
	"gone": handoff.StateMissing, "stray": handoff.StateOrphan,
}

// listFixture creates handoffs in every state below one repository.
func listFixture(t *testing.T) *env {
	t.Helper()

	testEnv := newEnv(t)
	ctx := context.Background()

	for _, name := range []string{"fetched", "idle", "unfetched", "gone"} {
		if err := testEnv.handoffs().Create(ctx, name, ""); err != nil {
			t.Fatalf("Create %s: %v", name, err)
		}
	}

	// Distinct contents keep the two agent commits from sharing an ID.
	project := filepath.Join(testEnv.root, "example.com", "o", "repo")
	testEnv.commit(filepath.Join(project, "fetched"), map[string]string{agentFile: "fetched\n"})
	testEnv.commit(filepath.Join(project, "unfetched"), map[string]string{agentFile: "unfetched\n"})

	if err := testEnv.handoffs().Fetch(ctx, "fetched"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if err := os.RemoveAll(filepath.Join(project, "gone")); err != nil {
		t.Fatal(err)
	}

	testEnv.git(testEnv.root, "init", "-q", filepath.Join(project, "stray"))

	return testEnv
}

func TestListReportsTheStateOfEachHandoff(t *testing.T) {
	t.Parallel()

	testEnv := listFixture(t)

	entries, err := testEnv.handoffs().List(context.Background(), false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	got := map[string]handoff.State{}
	for _, entry := range entries {
		got[entry.Name] = entry.State
	}

	if want := listedStates; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("states = %v, want %v", got, want)
	}
}

func TestListAllFindsClonesAndTheirOwners(t *testing.T) {
	t.Parallel()

	testEnv := listFixture(t)

	all, err := testEnv.handoffs().List(context.Background(), true)
	if err != nil {
		t.Fatalf("List all: %v", err)
	}

	if len(all) != 4 || all[0].Repo != "example.com/o/repo" || all[0].Owner != testEnv.owner {
		t.Errorf("List all = %+v, want the 4 clones with their owner", all)
	}

	got := map[string]handoff.State{}
	for _, entry := range all {
		got[entry.Name] = entry.State
	}

	// --all lists clones, so the one that is gone is not among them.
	want := maps.Clone(listedStates)
	delete(want, "gone")

	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("states = %v, want %v", got, want)
	}
}

// addSubmodules commits initialized submodules at paths to the owner, each
// with its own repository so that they share no objects.
func (e *env) addSubmodules(paths ...string) {
	e.t.Helper()

	for _, path := range paths {
		upstream := filepath.Join(e.t.TempDir(), path)
		e.git(e.root, "init", "-q", "-b", mainRef, upstream)
		e.commit(upstream, map[string]string{agentFile: path + "\n"})
		e.git(e.owner, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, path)
	}

	e.git(e.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-m", "add submodules")
}

// submoduleEnv creates a handoff of an owner whose submodule sub is
// initialized, so that create sends it to the clone.
func submoduleEnv(t *testing.T) *env {
	t.Helper()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")
	testEnv.create()

	return testEnv
}

// countingAgent is localAgent counting its runs.
type countingAgent struct {
	localAgent

	runs *atomic.Int32
}

func (a countingAgent) Run(ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer) error {
	a.runs.Add(1)

	return a.localAgent.Run(ctx, script, args, stdin, stdout)
}

// requireSubmodulesAt fails unless each submodule of the clone is checked out
// at the gitlink of its HEAD with the Git directory absorbed.
func (e *env) requireSubmodulesAt(paths ...string) {
	e.t.Helper()

	for _, path := range paths {
		want := e.git(e.clone(), "rev-parse", "HEAD:"+path)
		if got := e.git(filepath.Join(e.clone(), path), "rev-parse", "HEAD"); got != want {
			e.t.Errorf("submodule %s at %s, want %s", path, got, want)
		}

		if info, err := os.Stat(filepath.Join(e.clone(), path, ".git")); err != nil || info.IsDir() {
			e.t.Errorf("submodule %s keeps its Git directory in its work tree", path)
		}
	}

	if got := e.git(e.clone(), "status", "--porcelain"); got != "" {
		e.t.Errorf("clone status = %q, want clean", got)
	}
}

func TestCreateSendsEverySubmoduleInOneAgentRun(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	paths := []string{"a", "b", "c"}
	testEnv.addSubmodules(paths...)

	var runs atomic.Int32

	handoffs := testEnv.handoffs()
	handoffs.Agent = countingAgent{localAgent: localAgent{root: testEnv.root}, runs: &runs}

	if err := handoffs.Create(context.Background(), testName, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if got := runs.Load(); got != 2 {
		t.Errorf("agent runs = %d, want 2: the clone and the submodules", got)
	}

	testEnv.requireSubmodulesAt(paths...)
}

func TestUpdateSendsTheChangedSubmodules(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("a", "b")
	testEnv.create()
	testEnv.commit(filepath.Join(testEnv.owner, "a"), map[string]string{agentFile: "a on another commit\n"})
	testEnv.git(testEnv.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-am", "move a")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	testEnv.requireSubmodulesAt("a", "b")
}

func TestUpdateReplacesChangesInsideAMovedSubmodule(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("a")
	testEnv.create()

	inside := filepath.Join(testEnv.clone(), "a")
	for name, content := range map[string]string{agentFile: "changed\n", "untracked": "x\n"} {
		if err := os.WriteFile(filepath.Join(inside, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	testEnv.commit(filepath.Join(testEnv.owner, "a"), map[string]string{"later": "later\n"})
	testEnv.git(testEnv.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-am", "move a")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	want := testEnv.git(testEnv.owner, "rev-parse", "HEAD:a")
	if got := testEnv.git(inside, "rev-parse", "HEAD"); got != want {
		t.Errorf("submodule a at %s, want %s", got, want)
	}

	if got := testEnv.git(inside, "status", "--porcelain", "--untracked-files=no"); got != "" {
		t.Errorf("submodule a status = %q, want its commit checked out", got)
	}
}

func listedState(t *testing.T, testEnv *env) handoff.State {
	t.Helper()

	entries, err := testEnv.handoffs().List(context.Background(), false)
	if err != nil || len(entries) != 1 {
		t.Fatalf("List = %+v, %v; want one entry", entries, err)
	}

	return entries[0].State
}

func TestListLeavesTheInsideOfSubmodulesUninspected(t *testing.T) {
	t.Parallel()

	testEnv := submoduleEnv(t)
	sub := filepath.Join(testEnv.clone(), "sub")

	if err := os.WriteFile(filepath.Join(sub, agentFile), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(sub, "untracked"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := listedState(t, testEnv); got != handoff.StateIdle {
		t.Errorf("state with changes inside the submodule = %s, want %s", got, handoff.StateIdle)
	}
}

func TestListReportsAMovedSubmoduleAsDirty(t *testing.T) {
	t.Parallel()

	testEnv := submoduleEnv(t)
	testEnv.commit(filepath.Join(testEnv.clone(), "sub"), map[string]string{agentFile: "moved\n"})

	if got := listedState(t, testEnv); got != handoff.StateDirty {
		t.Errorf("state with the submodule on another commit = %s, want %s", got, handoff.StateDirty)
	}
}

func TestFetchLeavesTheInsideOfSubmodulesUnchecked(t *testing.T) {
	t.Parallel()

	testEnv := submoduleEnv(t)
	testEnv.commit(testEnv.clone(), map[string]string{"top": agentWork})

	if err := os.WriteFile(filepath.Join(testEnv.clone(), "sub", "untracked"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Errorf("Fetch with changes inside the submodule: %v", err)
	}
}

func TestFetchRefusesAMovedSubmodule(t *testing.T) {
	t.Parallel()

	testEnv := submoduleEnv(t)
	testEnv.commit(testEnv.clone(), map[string]string{"top": agentWork})
	testEnv.commit(filepath.Join(testEnv.clone(), "sub"), map[string]string{agentFile: "moved\n"})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err == nil {
		t.Error("Fetch with the submodule on another commit succeeded, want a refusal")
	}
}

// ownerGitCalls counts the Git commands that list runs in the owner's
// repository, by putting a git that logs them first on PATH.
func ownerGitCalls(t *testing.T, testEnv *env, all bool) int {
	t.Helper()

	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	// The git it runs is found on PATH without this directory: a git that is
	// itself a wrapper may look for the next git on PATH.
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + log + "\nPATH=${PATH#" + dir + ":} exec git \"$@\"\n"

	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil { //nolint:gosec // an executable
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if _, err := testEnv.handoffs().List(context.Background(), all); err != nil {
		t.Fatalf("List: %v", err)
	}

	out, err := os.ReadFile(log) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}

	return strings.Count(string(out), "-C "+testEnv.owner+" ")
}

//nolint:paralleltest // ownerGitCalls sets PATH
func TestListReadsTheOwnerWithAFixedNumberOfGitCommands(t *testing.T) {
	for _, all := range []bool{false, true} {
		testEnv := newEnv(t)
		testEnv.create()

		one := ownerGitCalls(t, testEnv, all)

		for _, name := range []string{"second", "third"} {
			if err := testEnv.handoffs().Create(context.Background(), name, ""); err != nil {
				t.Fatalf("Create %s: %v", name, err)
			}
		}

		if three := ownerGitCalls(t, testEnv, all); one == 0 || three != one {
			t.Errorf("all = %v: git commands in the owner = %d for one handoff, %d for three; want the same",
				all, one, three)
		}
	}
}

func TestClonesListsTheClonesBelowTheRootWithoutTheirInsides(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	outside := t.TempDir()

	for _, dir := range []string{
		"example.com/o/repo/a/.git", "example.com/o/repo/a/sub/.git", "example.com/o/repo/b c/.git",
		"example.com/o/other/x/.git", "example.com/o/empty",
	} {
		if err := os.MkdirAll(filepath.Join(testEnv.root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.MkdirAll(filepath.Join(outside, "y", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(testEnv.root, "example.com", "link")); err != nil {
		t.Fatal(err)
	}

	got, err := testEnv.handoffs().Clones(t.Context())
	if err != nil {
		t.Fatalf("Clones: %v", err)
	}

	slices.Sort(got)

	want := []string{
		filepath.Join(testEnv.root, "example.com/o/other/x"),
		filepath.Join(testEnv.root, "example.com/o/repo/a"),
		filepath.Join(testEnv.root, "example.com/o/repo/b c"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("Clones = %q, want %q", got, want)
	}
}

// ownerFile is what the owner commits to move ahead of the clone.
const ownerFile = "owner-file.txt"

func (e *env) send(refs ...string) {
	e.t.Helper()

	if err := e.handoffs().Send(context.Background(), testName, refs); err != nil {
		e.t.Fatalf("Send %v: %v", refs, err)
	}
}

func (e *env) fetchedBase() string {
	e.t.Helper()

	return e.git(e.owner, "config", "remote."+remote+".chelly-fetched-base")
}

func TestFetchChecksFromTheNearestSentCommit(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()

	older := testEnv.commit(testEnv.owner, map[string]string{"older.txt": ownerWork})
	testEnv.git(testEnv.owner, "branch", "older")
	newer := testEnv.commit(testEnv.owner, map[string]string{"newer.txt": ownerWork})

	// The nearest one is sent first, so it is neither the first nor the last
	// candidate.
	testEnv.send(testName)
	testEnv.send("older")

	for _, sent := range []string{newer, older} {
		testEnv.git(testEnv.clone(), "reset", "-q", "--hard", sent)
		testEnv.commit(testEnv.clone(), map[string]string{agentFile: sent})

		if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
			t.Fatalf("Fetch on top of %s: %v", sent, err)
		}

		if got := testEnv.fetchedBase(); got != sent {
			t.Errorf("chelly-fetched-base = %s, want the sent commit %s below the agent HEAD", got, sent)
		}
	}
}

func TestFetchChecksFromTheBaseWhenTheAgentMovesUpstream(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	base := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	testEnv.createOnBranch()
	testEnv.commit(testEnv.owner, map[string]string{ownerFile: ownerWork})
	testEnv.send()

	// upstream is a ref of the clone, which the agent can point anywhere.
	testEnv.commit(testEnv.clone(), map[string]string{"leak.log": "x"})
	testEnv.git(testEnv.clone(), "update-ref", "refs/remotes/upstream/"+testName, "HEAD")
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if !errors.Is(err, handoff.ErrIgnoredAdditions) || !strings.Contains(testEnv.out.String(), "leak.log") {
		t.Errorf("Fetch error = %v, output %q; want the commit below the moved upstream checked", err, testEnv.out.String())
	}

	if got := testEnv.fetchedBase(); got != base {
		t.Errorf("chelly-fetched-base = %s, want the base %s", got, base)
	}
}

func TestFetchRefusesAnAgentHEADOnNothingTheOwnerSent(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.git(testEnv.clone(), "switch", "-q", "--orphan", "unrelated")
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "neither the base nor what was sent") {
		t.Errorf("Fetch error = %v, want a history unrelated to the base refused", err)
	}
}

func TestFetchRefusesWithoutCommitsOnWhatWasSent(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.owner, map[string]string{ownerFile: ownerWork})
	testEnv.send()
	testEnv.git(testEnv.clone(), "reset", "-q", "--hard", "upstream/"+testName)

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "no commits") {
		t.Errorf("Fetch error = %v, want the owner's own commit refused as agent work", err)
	}
}

func (e *env) writeInClone(name, content string) {
	e.t.Helper()

	if err := os.WriteFile(filepath.Join(e.clone(), name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func TestFetchRefusesACloneWithoutCommitsOrWithUncommittedChanges(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if err == nil || !strings.Contains(err.Error(), "no commits") {
		t.Errorf("Fetch of an untouched clone error = %v, want no commits reported", err)
	}

	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})
	testEnv.writeInClone(agentFile, "edited\n")

	err = testEnv.handoffs().Fetch(context.Background(), testName)
	if err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Errorf("Fetch with an uncommitted change error = %v, want the clone refused as not clean", err)
	}

	if refs := testEnv.git(testEnv.owner, "for-each-ref", "refs/remotes/"+remote+"/"); refs != "" {
		t.Errorf("remote refs = %q, want nothing fetched", refs)
	}
}

func TestSendOfACommitTheCloneHasNeedsNoBundle(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	base := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	testEnv.createOnBranch()
	testEnv.send()

	if got := testEnv.git(testEnv.clone(), "rev-parse", "upstream/"+testName); got != base {
		t.Errorf("upstream = %s, want the base %s", got, base)
	}
}

func TestSendRefusesRefsThatAreNotOwnerBranches(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.git(testEnv.owner, "tag", "v1")

	for _, ref := range []string{"v1", "nonexistent"} {
		err := testEnv.handoffs().Send(context.Background(), testName, []string{ref})
		if !errors.Is(err, handoff.ErrHandoff) {
			t.Errorf("Send %s error = %v, want ErrHandoff", ref, err)
		}
	}

	if config := testEnv.git(testEnv.owner, "config", "--list"); strings.Contains(config, "chelly-sent") {
		t.Errorf("config = %q, want nothing recorded as sent", config)
	}

	if refs := testEnv.git(testEnv.clone(), "for-each-ref", "refs/remotes/upstream/"); refs != "" {
		t.Errorf("upstream refs = %q, want none", refs)
	}
}

func TestUpdateReturnsToTheRecordedBranchWhenTheTipIsUnchanged(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	base := testEnv.git(testEnv.owner, "rev-parse", "HEAD")
	testEnv.createOnBranch()
	testEnv.git(testEnv.clone(), "switch", "-q", "-c", "feat/idle")

	for _, want := range []string{"updated", "up to date"} {
		testEnv.out.Reset()

		if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
			t.Fatalf("Update: %v", err)
		}

		if !strings.Contains(testEnv.out.String(), want) {
			t.Errorf("output = %q, want %q", testEnv.out.String(), want)
		}
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != base {
		t.Errorf("clone HEAD = %s, want the base %s", got, base)
	}

	if got := testEnv.git(testEnv.clone(), "branch", "--format=%(refname:short)"); got != testName {
		t.Errorf("clone branches = %q, want only %s", got, testName)
	}
}

func TestUpdateAndRemoveRefuseUncommittedChanges(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.owner, map[string]string{ownerFile: ownerWork})
	testEnv.writeInClone("scratch", "x\n")

	err := testEnv.handoffs().Update(context.Background(), testName)
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("Update error = %v, want the uncommitted change refused", err)
	}

	err = testEnv.handoffs().Remove(context.Background(), testName, false)
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "uncommitted") {
		t.Errorf("Remove error = %v, want the uncommitted change refused", err)
	}

	if _, err := os.Stat(filepath.Join(testEnv.clone(), "scratch")); err != nil {
		t.Errorf("the uncommitted file did not survive: %v", err)
	}
}

func TestRemoveClearsTheRecordOfACloneThatIsGone(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := os.RemoveAll(testEnv.clone()); err != nil {
		t.Fatal(err)
	}

	if err := testEnv.handoffs().Remove(context.Background(), testName, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "remote"); got != "" {
		t.Errorf("remotes = %q, want none", got)
	}
}

func TestARemoteNotMadeByCreateIsRefusedByFetchAndClearedByRemove(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.git(testEnv.owner, "remote", "add", remote, "/nonexistent")

	err := testEnv.handoffs().Fetch(context.Background(), testName)
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "not created by chelly handoff") {
		t.Errorf("Fetch error = %v, want the remote refused", err)
	}

	if err := testEnv.handoffs().Remove(context.Background(), testName, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "remote"); got != "" {
		t.Errorf("remotes = %q, want none", got)
	}
}

func TestAgentScriptsRefuseAClonePathOutsideTheHandoffRoot(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "o", "repo", testName)

	for _, pathBelow := range []func(root string) string{
		func(string) string { return outside },
		// Below the root by its prefix only.
		func(root string) string { return root + "/example.com/../../o/repo/" + testName },
		// Not deep enough to be the clone of a repository.
		func(root string) string { return filepath.Join(root, "example.com") },
	} {
		testEnv := newEnv(t)
		testEnv.createOnBranch()

		path := pathBelow(testEnv.root)
		kept := filepath.Join(path, "kept")

		if err := os.MkdirAll(kept, 0o700); err != nil {
			t.Fatal(err)
		}

		testEnv.git(testEnv.owner, "config", "remote."+remote+".chelly-workspace", path)

		err := testEnv.handoffs().Remove(context.Background(), testName, true)
		if err == nil || !strings.Contains(err.Error(), "exit status 90") {
			t.Errorf("Remove of %s error = %v, want the guard's exit status 90", path, err)
		}

		for _, dir := range []string{kept, testEnv.clone()} {
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("Remove of %s deleted %s: %v", path, dir, err)
			}
		}
	}
}

func TestCreateSkipsAnUninitializedSubmodule(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")
	testEnv.git(testEnv.owner, "submodule", "deinit", "-q", "-f", "sub")

	var warnings bytes.Buffer

	handoffs := testEnv.handoffs()
	handoffs.Err = &warnings

	if err := handoffs.Create(context.Background(), testName, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if !strings.Contains(warnings.String(), "submodule sub is not initialized") {
		t.Errorf("warnings = %q, want the skipped submodule named", warnings.String())
	}

	if entries, err := os.ReadDir(filepath.Join(testEnv.clone(), "sub")); err != nil || len(entries) != 0 {
		t.Errorf("submodule directory of the clone = %v, %v; want it empty", entries, err)
	}
}

func TestCreateRefusesASubmoduleCommitTheOwnerLacks(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")
	testEnv.git(testEnv.owner, "update-index", "--cacheinfo", "160000,"+strings.Repeat("0", 39)+"1,sub")
	testEnv.git(testEnv.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-m", "dangling gitlink")

	err := testEnv.handoffs().Create(context.Background(), testName, "")
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "git submodule update") {
		t.Errorf("Create error = %v, want the missing submodule commit refused", err)
	}

	if _, err := os.Stat(testEnv.clone()); !os.IsNotExist(err) {
		t.Errorf("clone was created: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "remote"); got != "" {
		t.Errorf("remotes = %q, want none", got)
	}
}

func TestCreateFromCommitSendsNoSubmodules(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")

	if err := testEnv.handoffs().Create(context.Background(), testName, "HEAD"); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if entries, err := os.ReadDir(filepath.Join(testEnv.clone(), "sub")); err != nil || len(entries) != 0 {
		t.Errorf("submodule directory of the clone = %v, %v; want it empty", entries, err)
	}
}

func TestCreateRefusesAnUnknownCommit(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)

	err := testEnv.handoffs().Create(context.Background(), testName, strings.Repeat("0", 40))
	if !errors.Is(err, handoff.ErrHandoff) {
		t.Errorf("Create error = %v, want ErrHandoff", err)
	}

	if _, err := os.Stat(testEnv.clone()); !os.IsNotExist(err) {
		t.Errorf("clone was created: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "remote"); got != "" {
		t.Errorf("remotes = %q, want none", got)
	}
}

func TestCreateWithoutANameNeedsABranch(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.git(testEnv.owner, "switch", "-q", "--detach")

	err := testEnv.handoffs().Create(context.Background(), "", "")
	if !errors.Is(err, handoff.ErrHandoff) || !strings.Contains(err.Error(), "NAME") {
		t.Errorf("Create error = %v, want a name asked for", err)
	}

	if entries, err := os.ReadDir(testEnv.root); err != nil || len(entries) != 0 {
		t.Errorf("handoff root = %v, %v; want it empty", entries, err)
	}
}

func TestFetchOfADetachedCloneUsesTheRecordedBranch(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	testEnv.git(testEnv.clone(), "switch", "-q", "--detach")
	tip := testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := testEnv.handoffs().Fetch(context.Background(), testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if got := testEnv.git(testEnv.owner, "rev-parse", remote+"/"+testName); got != tip {
		t.Errorf("fetched tip = %s, want %s", got, tip)
	}
}

func TestHandoffOfADetachedWorktreeFollowsItsHEAD(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	worktree := filepath.Join(t.TempDir(), "worktree")
	testEnv.git(testEnv.owner, "worktree", "add", "-q", "--detach", worktree)

	handoffs := testEnv.handoffs()
	handoffs.Dir = worktree

	if err := handoffs.Create(context.Background(), testName, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "symbolic-ref", "--short", "HEAD"); got != testName {
		t.Errorf("clone branch = %s, want the handoff name %s", got, testName)
	}

	if config := testEnv.git(testEnv.owner, "config", "--list"); strings.Contains(config, "chelly-branch") {
		t.Errorf("config = %q, want no branch recorded", config)
	}

	sent := testEnv.commit(worktree, map[string]string{ownerFile: ownerWork})
	testEnv.commit(testEnv.owner, map[string]string{"elsewhere.txt": ownerWork})

	if err := handoffs.Send(context.Background(), testName, nil); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "upstream/"+testName); got != sent {
		t.Errorf("upstream = %s, want the worktree HEAD %s", got, sent)
	}

	if err := handoffs.Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if got := testEnv.git(testEnv.clone(), "rev-parse", "HEAD"); got != sent {
		t.Errorf("clone HEAD = %s, want the worktree HEAD %s", got, sent)
	}
}

// tracingAgent is localAgent whose Git logs the commands it starts to trace.
type tracingAgent struct {
	localAgent

	trace string
}

func (a tracingAgent) Run(ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer) error {
	return a.localAgent.Run(ctx, "export GIT_TRACE2_EVENT='"+a.trace+"'\n"+script, args, stdin, stdout)
}

func TestAgentScriptsStartNoBackgroundMaintenance(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")
	testEnv.git(testEnv.owner, "switch", "-q", "-c", testName)

	handoffs := testEnv.handoffs()
	trace := filepath.Join(t.TempDir(), "trace")
	handoffs.Agent = tracingAgent{localAgent: localAgent{root: testEnv.root}, trace: trace}
	ctx := context.Background()

	if err := handoffs.Create(ctx, testName, ""); err != nil {
		t.Fatalf("Create: %v", err)
	}

	testEnv.commit(testEnv.clone(), map[string]string{agentFile: agentWork})

	if err := handoffs.Fetch(ctx, testName); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	testEnv.git(testEnv.owner, "merge", "-q", "--ff-only", remote+"/"+testName)
	testEnv.commit(filepath.Join(testEnv.owner, "sub"), map[string]string{agentFile: "bumped\n"})
	testEnv.git(testEnv.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-am", "move sub")

	if err := handoffs.Update(ctx, testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	events, err := os.ReadFile(trace) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Contains(events, []byte(`"fetch"`)) {
		t.Fatalf("trace has no fetch, so it would not show maintenance either:\n%s", events)
	}

	for line := range bytes.SplitSeq(events, []byte("\n")) {
		if bytes.Contains(line, []byte(`"event":"start"`)) && bytes.Contains(line, []byte(`"maintenance"`)) {
			t.Errorf("agent script started maintenance: %s", line)
		}
	}
}

func (e *env) commitGitlinks(message string) {
	e.t.Helper()
	e.git(e.owner, "-c", "commit.gpgSign=false", "commit", "-q", "-am", message)
}

func TestUpdateSendsASubmoduleAddedSinceTheBase(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("a")
	testEnv.create()
	testEnv.addSubmodules("b")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	testEnv.requireSubmodulesAt("a", "b")
}

func TestUpdateDoesNotFetchSubmodulesFromTheirRemotes(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("a")
	testEnv.create()

	// The URL the owner cloned the submodule from is of no use to the agent.
	testEnv.git(testEnv.clone(), "config", "submodule.a.url", filepath.Join(t.TempDir(), "unreachable"))
	testEnv.git(filepath.Join(testEnv.clone(), "a"), "remote", "add", "origin", filepath.Join(t.TempDir(), "unreachable"))
	testEnv.git(testEnv.clone(), "config", "fetch.recurseSubmodules", "true")

	testEnv.commit(filepath.Join(testEnv.owner, "a"), map[string]string{agentFile: "a on a later commit\n"})
	testEnv.commitGitlinks("move a")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	testEnv.requireSubmodulesAt("a")
}

// failingAgent is localAgent failing the scripts that contain a marker.
type failingAgent struct {
	localAgent

	marker string
}

var errAgentFailed = errors.New("agent failed")

func (a failingAgent) Run(ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer) error {
	if strings.Contains(script, a.marker) {
		return errAgentFailed
	}

	return a.localAgent.Run(ctx, script, args, stdin, stdout)
}

func TestCreateThatFailsAtTheSubmodulesIsClearedByRemove(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("sub")

	failing := testEnv.handoffs()
	failing.Agent = failingAgent{localAgent: localAgent{root: testEnv.root}, marker: "absorbgitdirs"}

	if err := failing.Create(context.Background(), testName, ""); !errors.Is(err, errAgentFailed) {
		t.Fatalf("Create error = %v, want the failure of the submodules", err)
	}

	if err := testEnv.handoffs().Remove(context.Background(), testName, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	testEnv.create()
	testEnv.requireSubmodulesAt("sub")
}

func TestUpdateMovesASubmoduleTheCloneRecursesInto(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.addSubmodules("a")
	testEnv.create()
	// git submodule init makes the submodule one that switch recurses into.
	testEnv.git(testEnv.clone(), "config", "submodule.a.url", filepath.Join(t.TempDir(), "unreachable"))
	testEnv.git(testEnv.clone(), "config", "submodule.recurse", "true")

	testEnv.commit(filepath.Join(testEnv.owner, "a"), map[string]string{agentFile: "a on a newer commit\n"})
	testEnv.commitGitlinks("move a")

	if err := testEnv.handoffs().Update(context.Background(), testName); err != nil {
		t.Fatalf("Update: %v", err)
	}

	testEnv.requireSubmodulesAt("a")
}
