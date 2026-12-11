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

package ignorecheck_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/ignorecheck"
)

const (
	rootIgnore = ".gitignore"
	logRule    = "*.log\n"
	aLog       = "a.log"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "ignorecheck-home-")
	if err != nil {
		panic(err)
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

// fixture is an owner checkout (the policy) and a clone where candidate
// commits are made; candidate history is fetched into the owner repository,
// whose .git then serves as the object repository.
type fixture struct {
	t         *testing.T
	owner     string
	candidate string
	base      string
}

func newFixture(t *testing.T, baseFiles map[string]string) *fixture {
	t.Helper()

	root := t.TempDir()
	fixt := &fixture{t: t, owner: filepath.Join(root, "owner"), candidate: filepath.Join(root, "candidate"), base: ""}

	fixt.git(root, "init", "-q", "-b", "main", fixt.owner)
	fixt.git(fixt.owner, "config", "commit.gpgSign", "false")

	files := map[string]string{"tracked": "base\n"}
	maps.Copy(files, baseFiles)

	fixt.base = fixt.commit(fixt.owner, "base", files, nil)
	fixt.git(root, "clone", "-q", fixt.owner, fixt.candidate)
	fixt.git(fixt.candidate, "config", "commit.gpgSign", "false")

	return fixt
}

func (fixt *fixture) git(dir string, args ...string) string {
	fixt.t.Helper()

	//nolint:gosec // test helper running git on test-owned repositories
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		fixt.t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

// commit removes paths, writes files, stages both forcibly (ignore rules do
// not apply to what an agent may commit), and returns the new commit.
func (fixt *fixture) commit(dir, message string, files map[string]string, remove []string) string {
	fixt.t.Helper()

	for _, name := range remove {
		fixt.git(dir, "rm", "-rq", "--", name)
	}

	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			fixt.t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			fixt.t.Fatal(err)
		}

		fixt.git(dir, "add", "-f", "--", name)
	}

	fixt.git(dir, "commit", "-q", "--allow-empty", "-m", message)

	return fixt.git(dir, "rev-parse", "HEAD")
}

func (fixt *fixture) candidateCommit(files map[string]string, remove ...string) string {
	fixt.t.Helper()

	return fixt.commit(fixt.candidate, "candidate", files, remove)
}

func (fixt *fixture) check(tip string) (ignorecheck.Result, error) {
	fixt.t.Helper()
	fixt.git(fixt.owner, "fetch", "-q", fixt.candidate, "+HEAD:refs/remotes/candidate/head")

	result, err := ignorecheck.Check(context.Background(), filepath.Join(fixt.owner, ".git"), fixt.owner, fixt.base, tip)
	if err != nil {
		return result, fmt.Errorf("check: %w", err)
	}

	return result, nil
}

func paths(findings []ignorecheck.Finding) []string {
	out := make([]string, 0, len(findings))
	for _, finding := range findings {
		out = append(out, finding.Path)
	}

	return out
}

func assertPaths(t *testing.T, result ignorecheck.Result, err error, want ...string) {
	t.Helper()

	if err != nil {
		t.Fatalf("Check: %v", err)
	}

	got := strings.Join(paths(result.Findings), ",")
	if got != strings.Join(want, ",") {
		t.Errorf("findings = %q, want %q", got, strings.Join(want, ","))
	}
}

func TestCleanAdditionPassesAndReportsTheFixedRange(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule})
	tip := fixt.candidateCommit(map[string]string{"src/main.go": "package main\n"})

	result, err := fixt.check(tip)
	assertPaths(t, result, err)

	if result.Base != fixt.base || result.Tip != tip || result.Commits != 1 {
		t.Errorf("result = %+v, want base %s tip %s and 1 commit", result, fixt.base, tip)
	}
}

func TestRulesFromBaseGlobalAndInfoAreApplied(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{
		rootIgnore:       "*.log\n!keep.log\n",
		"sub/.gitignore": "secret\n",
	})
	global := filepath.Join(t.TempDir(), "global-ignore")

	if err := os.WriteFile(global, []byte(".env\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixt.git(fixt.owner, "config", "core.excludesFile", global)

	exclude := filepath.Join(fixt.owner, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("local-only\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	tip := fixt.candidateCommit(map[string]string{
		aLog: "", "keep.log": "", "sub/secret": "", "secret": "", ".env": "", "local-only": "", "ok": "",
	})

	result, err := fixt.check(tip)
	assertPaths(t, result, err, ".env", aLog, "local-only", "sub/secret")

	sources := map[string]string{}
	for _, finding := range result.Findings {
		sources[finding.Path] = finding.Source
	}

	if sources[aLog] != "base:.gitignore" || sources["sub/secret"] != "base:sub/.gitignore" ||
		sources[".env"] != global || !strings.HasSuffix(sources["local-only"], "/info/exclude") {
		t.Errorf("sources = %v", sources)
	}
}

func TestModifyingATrackedIgnoredPathIsNotAnAddition(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule, "tracked.log": "old\n"})
	tip := fixt.candidateCommit(map[string]string{"tracked.log": "new\n"})

	result, err := fixt.check(tip)
	assertPaths(t, result, err)
}

func TestPathAddedAndDeletedInsideTheRangeIsReported(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule})
	fixt.candidateCommit(map[string]string{"debug.log": "x"})
	tip := fixt.candidateCommit(nil, "debug.log")

	result, err := fixt.check(tip)
	assertPaths(t, result, err, "debug.log")

	if result.Commits != 2 {
		t.Errorf("commits = %d, want 2", result.Commits)
	}
}

func TestCandidateCannotLoosenTheBaseIgnore(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule})
	tip := fixt.candidateCommit(map[string]string{rootIgnore: "", aLog: ""})

	result, err := fixt.check(tip)
	assertPaths(t, result, err, aLog)
}

func TestDirectoryOnlyRuleMatchesFilesBelowIt(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: "build/\n"})
	tip := fixt.candidateCommit(map[string]string{"build/out": ""})

	result, err := fixt.check(tip)
	assertPaths(t, result, err, "build/out")
}

func TestPolicyDirectoryReplacedByFileIsJudgedAsAFile(t *testing.T) {
	t.Parallel()

	// "cache/" ignores only directories; in BASE "cache" is a directory
	// holding a .gitignore, but the candidate adds a file named "cache".
	fixt := newFixture(t, map[string]string{rootIgnore: "cache/\n", "cache/.gitignore": "x\n"})
	tip := fixt.candidateCommit(map[string]string{"cache": ""}, "cache")

	result, err := fixt.check(tip)
	assertPaths(t, result, err)
}

func TestOwnerIgnoreCaseIsPreserved(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule})
	fixt.git(fixt.owner, "config", "core.ignoreCase", "true")
	tip := fixt.candidateCommit(map[string]string{"A.LOG": ""})

	result, err := fixt.check(tip)
	assertPaths(t, result, err, "A.LOG")
}

func TestPathspecMagicIsALiteralName(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{rootIgnore: logRule})
	tip := fixt.candidateCommit(map[string]string{":(glob)*.log": "", "[a].txt": ""})

	result, err := fixt.check(tip)
	assertPaths(t, result, err, ":(glob)*.log")
}

func TestGitlinkAdditionIsRejected(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, nil)
	fixt.git(fixt.candidate, "update-index", "--add", "--cacheinfo", "160000,"+fixt.base+",vendor/lib")
	fixt.git(fixt.candidate, "commit", "-q", "-m", "gitlink")

	_, err := fixt.check(fixt.git(fixt.candidate, "rev-parse", "HEAD"))
	if !errors.Is(err, ignorecheck.ErrIntake) || !strings.Contains(err.Error(), "gitlink") {
		t.Errorf("error = %v, want a gitlink rejection", err)
	}
}

func TestMergeHistoryIsRejected(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, nil)
	fixt.candidateCommit(map[string]string{"a": ""})
	fixt.git(fixt.candidate, "switch", "-q", "-c", "side", fixt.base)
	fixt.candidateCommit(map[string]string{"b": ""})
	fixt.git(fixt.candidate, "switch", "-q", "main")
	fixt.git(fixt.candidate, "merge", "-q", "--no-edit", "side")

	_, err := fixt.check(fixt.git(fixt.candidate, "rev-parse", "HEAD"))
	if !errors.Is(err, ignorecheck.ErrIntake) || !strings.Contains(err.Error(), "unsupported history") {
		t.Errorf("error = %v, want an unsupported history rejection", err)
	}
}

func TestEmptyRangeIsRejected(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, nil)

	if _, err := fixt.check(fixt.base); !errors.Is(err, ignorecheck.ErrIntake) {
		t.Errorf("error = %v, want ErrIntake", err)
	}
}

func TestMissingConfiguredGlobalExcludesFailsClosed(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, nil)
	fixt.git(fixt.owner, "config", "core.excludesFile", filepath.Join(t.TempDir(), "missing"))
	tip := fixt.candidateCommit(map[string]string{"a": ""})

	if _, err := fixt.check(tip); !errors.Is(err, ignorecheck.ErrIntake) {
		t.Errorf("error = %v, want ErrIntake", err)
	}
}

func TestSymlinkedGitignoreInBaseIsNotFollowed(t *testing.T) {
	t.Parallel()

	fixt := newFixture(t, map[string]string{"rules": logRule})

	if err := os.Symlink("rules", filepath.Join(fixt.owner, rootIgnore)); err != nil {
		t.Fatal(err)
	}

	fixt.git(fixt.owner, "add", rootIgnore)
	fixt.git(fixt.owner, "commit", "-q", "-m", "symlink")
	fixt.base = fixt.git(fixt.owner, "rev-parse", "HEAD")
	fixt.git(fixt.candidate, "pull", "-q", "--ff-only")
	tip := fixt.candidateCommit(map[string]string{aLog: ""})

	result, err := fixt.check(tip)
	assertPaths(t, result, err)
}
