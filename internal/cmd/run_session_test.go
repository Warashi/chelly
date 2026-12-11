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
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/cmd"
	"github.com/Warashi/chelly/internal/session"
)

const (
	containerGhq   = "/home/user/ghq"
	profileEnv     = "CHELLY_AGENT_PROFILE"
	profileWeb     = "web"
	podmanIdleBody = `case "$1" in image) echo abc123;; ps) ;; *) exit 1;; esac`
)

var errExecCaptured = errors.New("exec captured")

type launch struct {
	args    []string
	profile string
	called  bool
}

// sessionFixture configures chelly with a workspace root, a notes clone the
// configuration always mounts and that is the session directory, and a web profile.
func sessionFixture(t *testing.T, podmanBody string) (string, string) {
	t.Helper()

	podman, _ := fakePodman(t, podmanBody)

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	notes := makeClone(t, root, "github.com/example/notes/notes")
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `
container_cmd = "`+podman+`"
additional_mounts = ["/nix:/nix:ro", "`+notes+`:`+containerGhq+`/github.com/example/notes"]
handoff_workspaces = "`+root+`"
handoff_ghq_root = "`+containerGhq+`"
handoff_session_directory = "`+notes+`"

[profiles.web]
additional_mounts = ["/web.json:/etc/managed.json:ro"]
`)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	// --handoff enters the session directory; t.Chdir restores the original one.
	t.Chdir(t.TempDir())

	return root, notes
}

func makeClone(t *testing.T, root, path string) string {
	t.Helper()

	clone := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Join(clone, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	return clone
}

// captureExec records the runtime arguments and the profile the runtime would see.
func captureExec(t *testing.T) *launch {
	t.Helper()

	got := &launch{args: nil, profile: "", called: false}

	cmd.SetExecContainer(t, func(_ string, args []string) error {
		got.args = args
		got.profile = os.Getenv(profileEnv)
		got.called = true

		return errExecCaptured
	})

	return got
}

func volumes(args []string) []string {
	var mounts []string

	for i, arg := range args {
		if arg == "--volume" && i+1 < len(args) {
			mounts = append(mounts, args[i+1])
		}
	}

	return mounts
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRunHandoff_MountsTheClonesAfterTheConfigAndProfileMounts(t *testing.T) {
	root, notes := sessionFixture(t, podmanIdleBody)
	lib := makeClone(t, root, "github.com/acme/lib/fix")
	got := captureExec(t)

	err := runChelly(t, "--handoff", "fix", "--profile", "web", "--", "claude", "--resume")
	if !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := []string{
		notes + ":" + notes,
		"/nix:/nix:ro",
		notes + ":" + containerGhq + "/github.com/example/notes",
		"/web.json:/etc/managed.json:ro",
		lib + ":" + containerGhq + "/github.com/acme/lib",
	}
	if mounts := volumes(got.args); !slices.Equal(mounts, want) {
		t.Errorf("mounts = %v, want %v", mounts, want)
	}

	if tail := got.args[len(got.args)-2:]; !slices.Equal(tail, []string{"claude", "--resume"}) {
		t.Errorf("command = %v, want claude --resume", tail)
	}

	if !strings.Contains(strings.Join(got.args, " "), "--workdir "+notes) || got.profile != profileWeb {
		t.Errorf("args = %v, profile = %q, want the session directory and web", got.args, got.profile)
	}
}

func TestRun_PassesFlagsAfterTheCommandToIt(t *testing.T) {
	sessionFixture(t, podmanIdleBody)
	t.Setenv(profileEnv, profileWeb)
	got := captureExec(t)

	if err := runChelly(t, "claude", "--handoff", "x"); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if tail := got.args[len(got.args)-3:]; !slices.Equal(tail, []string{"claude", "--handoff", "x"}) {
		t.Errorf("command = %v, want claude --handoff x", tail)
	}

	if got.profile != "" {
		t.Errorf("profile = %q, want an inherited profile name dropped", got.profile)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_RefusesUnknownProfilesAndHandoffs(t *testing.T) {
	sessionFixture(t, podmanIdleBody)
	got := captureExec(t)

	if err := runChelly(t, "--profile", "nope"); !errors.Is(err, cmd.ErrUnknownProfile) {
		t.Errorf("run --profile nope = %v, want %v", err, cmd.ErrUnknownProfile)
	}

	if err := runChelly(t, "--profile", ""); !errors.Is(err, cmd.ErrUnknownProfile) {
		t.Errorf("run --profile '' = %v, want %v", err, cmd.ErrUnknownProfile)
	}

	for _, name := range []string{"nothing", "a\tb", ""} {
		if err := runChelly(t, "--handoff", name); err == nil {
			t.Errorf("run --handoff %q succeeded", name)
		}
	}

	if got.called {
		t.Errorf("the runtime was started with %v", got.args)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRunHandoff_DefaultBranchNamesStartASingleSession(t *testing.T) {
	root, notes := sessionFixture(t, podmanIdleBody)
	makeClone(t, root, "github.com/acme/lib/main")
	got := captureExec(t)

	if err := runChelly(t, "--handoff", "main"); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := []string{notes + ":" + notes, "/nix:/nix:ro", notes + ":" + containerGhq + "/github.com/example/notes"}
	if mounts := volumes(got.args); !slices.Equal(mounts, want) {
		t.Errorf("mounts = %v, want %v", mounts, want)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_InACloneDoesNotStartWhenRunningContainersAreUnknown(t *testing.T) {
	root, _ := sessionFixture(t, `case "$1" in image) echo abc123;; *) exit 125;; esac`)
	app := makeClone(t, root, "github.com/example/app/fix")
	got := captureExec(t)

	t.Chdir(app)

	if err := runChelly(t); err == nil || got.called {
		t.Errorf("run = %v, started = %v, want a refusal", err, got.called)
	}
}

func TestRunHandoff_RefusesClonesAnotherContainerMounts(t *testing.T) {
	root, notes := sessionFixture(t, `case "$1" in
image) echo abc123 ;;
ps) echo abc ;;
inspect) printf '%s\n' /nix "$BUSY_CLONE" ;;
*) exit 1 ;;
esac`)
	lib := makeClone(t, root, "github.com/acme/lib/fix")
	app := makeClone(t, root, "github.com/example/app/fix")
	got := captureExec(t)

	t.Setenv("BUSY_CLONE", app+"/sub")
	cmd.SetBusyWait(t, 0)

	err := runChelly(t, "--handoff", "fix")
	if !errors.Is(err, session.ErrBusy) || got.called {
		t.Fatalf("run = %v, started = %v, want %v", err, got.called, session.ErrBusy)
	}

	message := err.Error()
	if !strings.HasSuffix(message, ": "+app) || strings.Contains(message, lib) || strings.Contains(message, notes) {
		t.Errorf("error = %q, want only %s", err, app)
	}
}

func complete(t *testing.T, args ...string) []string {
	t.Helper()

	var stdout bytes.Buffer

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetOut(&stdout)
	rootCmd.SetArgs(append([]string{"__complete", cmdRun}, args...))

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("complete %v: %v", args, err)
	}

	return strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_CompletesHandoffAndProfileNames(t *testing.T) {
	root, _ := sessionFixture(t, podmanIdleBody)
	makeClone(t, root, "github.com/acme/lib/fix")
	makeClone(t, root, "github.com/example/app/fix")

	want := []string{"fix\tgithub.com/acme/lib, github.com/example/app", ":4"}
	if got := complete(t, "--handoff", "f"); !slices.Equal(got, want) {
		t.Errorf("handoff completion = %q, want %q", got, want)
	}

	if got := complete(t, "--profile", ""); !slices.Equal(got, []string{"web", ":4"}) {
		t.Errorf("profile completion = %q, want web", got)
	}
}
