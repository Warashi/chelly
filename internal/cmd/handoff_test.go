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

package cmd_test

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/cmd"
	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/handoff"
)

// execAfterImage is a fake runtime body: it reports the image as present and
// runs the command after the image name on the host.
const (
	topicName  = "topic"
	ownerName  = "Owner"
	ownerEmail = "owner@example.invalid"
)

const execAfterImage = `case "$1" in image) echo abc123; exit 0;; esac
while [ "$1" != "chelly:latest" ]; do shift; done
shift
exec "$@"`

// newHandoffRepo returns a handoff root and an owner repository with one
// commit below a ghq root.
func newHandoffRepo(t *testing.T) (string, string) {
	t.Helper()

	tmp := t.TempDir()
	root := filepath.Join(tmp, "handoff")
	owner := filepath.Join(tmp, "ghq", "example.com", "o", "repo")

	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"init", "-q", "-b", "main", owner},
		{"-C", owner, "config", "ghq.root", filepath.Join(tmp, "ghq")},
		{"-C", owner, "commit", "-q", "--allow-empty", "-m", "base"},
	} {
		//nolint:gosec // test helper running git on test-owned repositories
		if out, err := exec.CommandContext(context.Background(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	return root, owner
}

func setHandoffEnv(t *testing.T) {
	t.Helper()

	setHandoffEnvWith(t, execAfterImage, "")
}

// setHandoffEnvWith fakes the runtime with body, adds config to the
// configuration, and returns the log of the runtime calls.
func setHandoffEnvWith(t *testing.T, body, config string) string {
	t.Helper()

	podman, calls := fakePodman(t, body)
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"`+"\n"+config)

	for name, value := range map[string]string{
		"XDG_CONFIG_HOME":     configHome,
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     ownerName,
		"GIT_AUTHOR_EMAIL":    ownerEmail,
		"GIT_COMMITTER_NAME":  ownerName,
		"GIT_COMMITTER_EMAIL": ownerEmail,
	} {
		t.Setenv(name, value)
	}

	return calls
}

const handoffCommand = "handoff"

func runHandoff(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var stdout bytes.Buffer

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs(append([]string{handoffCommand}, args...))

	err := rootCmd.Execute()

	return stdout.String(), err
}

// cloneOwnerRepo clones an owner repository next to it under the same ghq root.
func cloneOwnerRepo(t *testing.T, first, name string) string {
	t.Helper()

	second := filepath.Join(filepath.Dir(first), name)
	ghqRoot := filepath.Dir(filepath.Dir(filepath.Dir(first)))

	for _, args := range [][]string{
		{"clone", "-q", first, second},
		{"-C", second, "config", "ghq.root", ghqRoot},
	} {
		//nolint:gosec // test helper running git on test-owned repositories
		if out, err := exec.CommandContext(context.Background(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	return second
}

func TestHandoff_SameNameAcrossRepositories(t *testing.T) {
	setHandoffEnv(t)

	root, first := newHandoffRepo(t)
	second := cloneOwnerRepo(t, first, "other")

	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(first)

	if out, err := runHandoff(t, "create", "topic", "--repo", first, "--repo", second); err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}

	out, err := runHandoff(t, "list", "--all", "--json")
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	var entries []handoff.Entry
	if err := json.Unmarshal([]byte(out), &entries); err != nil {
		t.Fatalf("list output %q: %v", out, err)
	}

	if len(entries) != 2 || entries[0].State != handoff.StateIdle ||
		entries[0].Repo != "example.com/o/other" || entries[1].Repo != "example.com/o/repo" {
		t.Errorf("entries = %+v, want idle topic clones of both repositories", entries)
	}

	if out, err := runHandoff(t, "remove", "topic", "--every-repo"); err != nil {
		t.Fatalf("remove: %v\n%s", err, out)
	}

	if out, _ := runHandoff(t, "list", "--all", "--json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("list after remove = %q, want []", out)
	}
}

func TestHandoffCreate_RunsTheAgentInTheHandoffRootWithoutOwnerSecrets(t *testing.T) {
	podman, logFile := fakePodman(t, execAfterImage)
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"`)

	for name, value := range map[string]string{
		"XDG_CONFIG_HOME":     configHome,
		"CHELLY_INHERIT_ENV":  "SSH_AUTH_SOCK,TERM",
		"SSH_AUTH_SOCK":       "/owner/agent.sock",
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     ownerName,
		"GIT_AUTHOR_EMAIL":    ownerEmail,
		"GIT_COMMITTER_NAME":  ownerName,
		"GIT_COMMITTER_EMAIL": ownerEmail,
	} {
		t.Setenv(name, value)
	}

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	var stdout bytes.Buffer

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs([]string{"handoff", "create", "topic"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("handoff create: %v", err)
	}

	clone := filepath.Join(root, "example.com", "o", "repo", "topic")
	if got := strings.TrimSpace(stdout.String()); got != clone {
		t.Errorf("output = %q, want %q", got, clone)
	}

	calls := readCalls(t, logFile)

	volumeMount := "--mount type=volume,src=" + config.DefaultHandoffVolume + ",dst=" + root
	for _, want := range []string{volumeMount, "--workdir " + root, "--env TERM", "bash -euc"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}

	for _, unwanted := range []string{"--tty", "--env SSH_AUTH_SOCK", "--volume " + root, "--volume " + owner} {
		if strings.Contains(calls, unwanted) {
			t.Errorf("calls contain %q:\n%s", unwanted, calls)
		}
	}
}

func TestHandoffCreate_UsesTheHandoffProfile(t *testing.T) {
	podman, logFile := fakePodman(t, execAfterImage)
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"

[profiles.default]
run_args = ["--network=default"]

[profiles.handoff]
run_args = ["--network=none"]
pre_run = [["sh", "-c", 'printf "%s|%s|%s" "$CHELLY_AGENT_PROFILE" "$CHELLY_HANDOFF_VOLUME" "$(pwd -P)" > "$HOOK_LOG"']]
`)
	setHandoffEnv(t)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv(hookLogEnv, filepath.Join(configHome, "hook.log"))

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	if out, err := runHandoff(t, "create", "topic"); err != nil {
		t.Fatalf("handoff create: %v\n%s", err, out)
	}

	calls := readCalls(t, logFile)
	if !strings.Contains(calls, "--network=none") || strings.Contains(calls, "--network=default") {
		t.Errorf("calls do not use only the handoff profile:\n%s", calls)
	}

	physicalOwner, err := filepath.EvalSymlinks(owner)
	if err != nil {
		t.Fatal(err)
	}

	if log := hookLog(t); log != config.HandoffProfile+"|"+config.DefaultHandoffVolume+"|"+physicalOwner {
		t.Errorf("hook saw %q, want the handoff profile and volume in the current directory", log)
	}

	second := cloneOwnerRepo(t, owner, "other")
	counter := filepath.Join(configHome, "count")

	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"

[profiles.handoff]
pre_run = [["sh", "-c", 'echo x >> "$COUNTER"']]
`)
	t.Setenv("COUNTER", counter)

	if out, err := runHandoff(t, "create", "more", "--repo", owner, "--repo", second); err != nil {
		t.Fatalf("handoff create in two repositories: %v\n%s", err, out)
	}

	if runs, _ := os.ReadFile(counter); string(runs) != "x\n" { //nolint:gosec // test-owned path
		t.Errorf("pre_run ran %q, want once for both repositories", runs)
	}
}

func TestHandoffLogAndTake(t *testing.T) {
	setHandoffEnv(t)

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	if out, err := runHandoff(t, "create", topicName); err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}

	clone := strings.TrimSpace(mustHandoff(t, "where")) + "/" + topicName

	// The agent commit sits right on the owner's HEAD, where a fast-forward
	// would keep the agent's committer and the missing signature.
	t.Setenv("GIT_COMMITTER_NAME", "Agent")
	gitIn(t, clone, "commit", "-q", "--allow-empty", "-m", "agent work")
	t.Setenv("GIT_COMMITTER_NAME", ownerName)

	mustHandoff(t, "fetch", topicName)

	for _, args := range [][]string{{topicName, "--format=%s"}, {topicName, "--", "--format=%s"}} {
		if got := mustHandoff(t, append([]string{"log"}, args...)...); got != "agent work\n" {
			t.Errorf("log %v = %q, want the fetched commit subject", args, got)
		}
	}

	if _, err := runHandoff(t, "take", topicName, "HEAD", "--repo", owner, "--repo", owner); err == nil {
		t.Error("take with COMMIT in two repositories succeeded")
	}

	mustHandoff(t, "take", topicName)

	if got := gitIn(t, owner, "log", "-1", "--format=%s %cn"); got != "agent work "+ownerName {
		t.Errorf("owner HEAD = %q, want the taken commit recreated by the owner", got)
	}
}

func TestHandoffArchive_WritesTheCloneFilesOfAnotherRepository(t *testing.T) {
	setHandoffEnv(t)

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	mustHandoff(t, "create", topicName)
	clone := strings.TrimSpace(mustHandoff(t, "where")) + "/" + topicName

	if err := os.WriteFile(filepath.Join(clone, "agent.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	gitIn(t, clone, "add", "agent.txt")
	gitIn(t, clone, "commit", "-q", "-m", "agent work")
	t.Chdir(t.TempDir())

	if _, err := runHandoff(t, "archive", "--repo", owner); err == nil {
		t.Error("archive without NAME succeeded")
	}

	out := mustHandoff(t, "archive", "--repo", owner, topicName, "agent.txt")

	reader := tar.NewReader(strings.NewReader(out))

	header, err := reader.Next()
	if err != nil {
		t.Fatalf("reading tar: %v", err)
	}

	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}

	if header.Name != "agent.txt" || string(content) != "work\n" {
		t.Errorf("archive = %s %q, want agent.txt as committed", header.Name, content)
	}

	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("archive has more than agent.txt: %v", err)
	}
}

func TestHandoffCreate_FromPullRequest(t *testing.T) {
	setHandoffEnv(t)

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	upstream := filepath.Join(t.TempDir(), "upstream")
	gitIn(t, owner, "clone", "-q", owner, upstream)
	gitIn(t, upstream, "commit", "-q", "--allow-empty", "-m", "pull request")
	head := gitIn(t, upstream, "rev-parse", "HEAD")
	gitIn(t, upstream, "update-ref", "refs/pull/7/head", head)

	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"headRefOid\":\"" + head + "\",\"url\":\"" + upstream + "/pull/7\"}'\n"

	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o700); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ownerHead := gitIn(t, owner, "rev-parse", "HEAD")

	if _, err := runHandoff(t, "create", "--pr", "7", "name", "HEAD"); err == nil {
		t.Error("create --pr with COMMIT succeeded")
	}

	clone := strings.TrimSpace(mustHandoff(t, "create", "--pr", "7"))

	if filepath.Base(clone) != "upstream-pr-7" || gitIn(t, clone, "rev-parse", "HEAD") != head {
		t.Errorf("clone %s is not upstream-pr-7 at the pull request head %s", clone, head)
	}

	if got := gitIn(t, owner, "rev-parse", "HEAD"); got != ownerHead {
		t.Errorf("owner HEAD moved to %s", got)
	}
}

func mustHandoff(t *testing.T, args ...string) string {
	t.Helper()

	out, err := runHandoff(t, args...)
	if err != nil {
		t.Fatalf("handoff %v: %v\n%s", args, err, out)
	}

	return out
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	//nolint:gosec // test helper running git on test-owned repositories
	out, err := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

// twoRepoTopic creates the clone topic in two repositories with a new owner
// commit on main in each, and leaves the current directory in neither.
func twoRepoTopic(t *testing.T) (string, string) {
	t.Helper()

	setHandoffEnv(t)

	root, first := newHandoffRepo(t)
	second := cloneOwnerRepo(t, first, "other")

	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	// Outside the owners, the ghq root comes from the global Git config.
	global := filepath.Join(t.TempDir(), "gitconfig")

	ghqRoot := filepath.Dir(filepath.Dir(filepath.Dir(first)))
	if err := os.WriteFile(global, []byte("[ghq]\n\troot = "+ghqRoot+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Chdir(t.TempDir())

	mustHandoff(t, "create", "topic", "--repo", first, "--repo", second)

	for _, owner := range []string{first, second} {
		gitIn(t, owner, "commit", "-q", "--allow-empty", "-m", "owner work")
	}

	return first, second
}

//nolint:paralleltest // twoRepoTopic sets the environment
func TestHandoffSend_EveryRepo(t *testing.T) {
	first, second := twoRepoTopic(t)

	mustHandoff(t, "send", "--every-repo", "topic")

	for _, owner := range []string{first, second} {
		clone := filepath.Join(strings.TrimSpace(mustHandoffIn(t, owner, "where")), "topic")
		if got, want := gitIn(t, clone, "rev-parse", "upstream/main"), gitIn(t, owner, "rev-parse", "main"); got != want {
			t.Errorf("upstream/main of the clone of %s = %s, want %s", owner, got, want)
		}
	}

	if _, err := runHandoff(t, "send", "--every-repo", "topic", "main"); err == nil {
		t.Error("send with REF in two repositories succeeded")
	}
}

func TestHandoffLog_EveryRepo(t *testing.T) {
	first, second := twoRepoTopic(t)

	for _, owner := range []string{first, second} {
		clone := filepath.Join(strings.TrimSpace(mustHandoffIn(t, owner, "where")), "topic")
		gitIn(t, clone, "commit", "-q", "--allow-empty", "-m", "agent work in "+filepath.Base(owner))
		mustHandoff(t, "fetch", "--repo", owner, "topic")
	}

	out := mustHandoff(t, "log", "--every-repo", "topic", "--format=%s")
	for _, want := range []string{"agent work in repo", "agent work in other"} {
		if !strings.Contains(out, want) {
			t.Errorf("log --every-repo = %q, want %q", out, want)
		}
	}

	// Without --every-repo, log reads only the owner's repositories, so a
	// broken runtime must not matter.
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "/nonexistent/podman"`)
	t.Setenv("XDG_CONFIG_HOME", configHome)

	if got := mustHandoff(t, "log", "--repo", second, "topic", "--format=%s"); got != "agent work in other\n" {
		t.Errorf("log --repo = %q, want only the commit of that repository", got)
	}
}

// mustHandoffIn runs a handoff command from dir and returns to where it was.
func mustHandoffIn(t *testing.T, dir string, args ...string) string {
	t.Helper()

	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	defer t.Chdir(previous)

	return mustHandoff(t, args...)
}
