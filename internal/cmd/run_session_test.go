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
	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/session"
)

const (
	containerGhq   = "/home/user/ghq"
	profileEnv     = "CHELLY_AGENT_PROFILE"
	hookLogEnv     = "HOOK_LOG"
	profileWeb     = "web"
	nixMount       = "/nix:/nix:ro"
	argHandoff     = "--handoff"
	podmanIdleBody = `case "$1" in image) echo abc123;; ps) ;; *) exit 1;; esac`
)

// recordingHook prints to stdout, which must not reach chelly's, and records
// what a pre_run command sees in $HOOK_LOG.
const recordingHook = `echo hook output; printf "%s|%s|%s|%s" ` +
	`"$CHELLY_AGENT_PROFILE" "$CHELLY_SESSION_NAME" "$CHELLY_RUN_MOUNTS" "$(pwd -P)" >"$HOOK_LOG"`

var errExecCaptured = errors.New("exec captured")

type launch struct {
	args    []string
	session string
	called  bool
}

// sessionFixture configures chelly with a handoff root, a notes clone the
// configuration always mounts and that is the session directory, a web
// workspace, and profiles: default, web with a hook that records what it sees
// in $HOOK_LOG, and broken with a failing hook.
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
additional_mounts = ["`+nixMount+`", "`+notes+`:`+containerGhq+`/github.com/example/notes"]
handoff_root = "`+root+`"
handoff_ghq_root = "`+containerGhq+`"
handoff_session_directory = "`+notes+`"

[profiles.default]
run_args = ["--network=default"]

[profiles.web]
run_args = ["--network=web"]
pre_run = [
  ["sh", "-c", '`+recordingHook+`'],
  ["true"],
]

[profiles.broken]
pre_run = [["false"]]

[profiles.pull]
run_args = ["--pull=always"]

[workspaces.web]
additional_mounts = ["/web.json:/etc/managed.json:ro"]
`)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv(hookLogEnv, filepath.Join(configHome, "hook.log"))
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

	got := &launch{args: nil, session: "", called: false}

	cmd.SetExecContainer(t, func(_ string, args []string) error {
		got.args = args
		got.session = os.Getenv("CHELLY_SESSION_NAME")
		got.called = true

		return errExecCaptured
	})

	return got
}

// network returns the --network argument of a run.
func network(args []string) string {
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "--network="); ok {
			return value
		}
	}

	return ""
}

func hookLog(t *testing.T) string {
	t.Helper()

	data, err := os.ReadFile(os.Getenv(hookLogEnv)) //nolint:gosec // test-owned path
	if err != nil {
		t.Fatalf("reading the hook log: %v", err)
	}

	return string(data)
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
func TestRunHandoff_MountsTheClonesAfterTheConfigAndWorkspaceMounts(t *testing.T) {
	root, notes := sessionFixture(t, podmanIdleBody)
	lib := makeClone(t, root, "github.com/acme/lib/fix")
	got := captureExec(t)

	err := runChelly(t, argHandoff, "fix", "--profile", profileWeb, "--workspace", profileWeb, "--", "claude", "--resume")
	if !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := []string{
		notes + ":" + notes,
		nixMount,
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

	if !strings.Contains(strings.Join(got.args, " "), "--workdir "+notes) || network(got.args) != profileWeb {
		t.Errorf("args = %v, want the session directory and the web network", got.args)
	}

	label := container.ClonesLabel + `=["` + lib + `"]`
	if !slices.Contains(got.args, label) {
		t.Errorf("args = %v, want the label %s", got.args, label)
	}

	wantHook := profileWeb + "|fix|" + strings.Join(want[1:], ",") + "|" + notes
	if log := hookLog(t); log != wantHook {
		t.Errorf("hook saw %q, want %q", log, wantHook)
	}
}

func TestRun_PassesFlagsAfterTheCommandToIt(t *testing.T) {
	sessionFixture(t, podmanIdleBody)
	t.Setenv(profileEnv, profileWeb)
	got := captureExec(t)

	if err := runChelly(t, "claude", argHandoff, "x"); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if tail := got.args[len(got.args)-3:]; !slices.Equal(tail, []string{"claude", argHandoff, "x"}) {
		t.Errorf("command = %v, want claude --handoff x", tail)
	}

	if network(got.args) != config.DefaultProfile {
		t.Errorf("network = %q, want the default profile despite an inherited profile name", network(got.args))
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_ProfileAndWorkspaceAreSelectedSeparately(t *testing.T) {
	_, notes := sessionFixture(t, podmanIdleBody)
	got := captureExec(t)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	base := []string{cwd + ":" + cwd, nixMount, notes + ":" + containerGhq + "/github.com/example/notes"}

	if err := runChelly(t, "--profile", profileWeb); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if mounts := volumes(got.args); !slices.Equal(mounts, base) || network(got.args) != profileWeb {
		t.Errorf("--profile web: args = %v, want no added mounts and the web network", got.args)
	}

	if err := runChelly(t, "--workspace", profileWeb); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := append(slices.Clone(base), "/web.json:/etc/managed.json:ro")
	if mounts := volumes(got.args); !slices.Equal(mounts, want) || network(got.args) != config.DefaultProfile {
		t.Errorf("--workspace web: args = %v, want the web mounts and the default network", got.args)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_RefusesUnknownProfilesFailingHooksAndHandoffs(t *testing.T) {
	sessionFixture(t, podmanIdleBody)
	got := captureExec(t)

	if err := runChelly(t, "--profile", "nope"); !errors.Is(err, cmd.ErrUnknownProfile) {
		t.Errorf("run --profile nope = %v, want %v", err, cmd.ErrUnknownProfile)
	}

	if err := runChelly(t, "--profile", ""); !errors.Is(err, cmd.ErrUnknownProfile) {
		t.Errorf("run --profile '' = %v, want %v", err, cmd.ErrUnknownProfile)
	}

	if err := runChelly(t, "--profile", "broken"); err == nil {
		t.Error("run --profile broken succeeded despite its failing hook")
	}

	if err := runChelly(t, "--profile", "pull"); !errors.Is(err, container.ErrPullOptionConflict) {
		t.Errorf("run --profile pull = %v, want %v", err, container.ErrPullOptionConflict)
	}

	for _, name := range []string{"nope", ""} {
		if err := runChelly(t, "--workspace", name); !errors.Is(err, cmd.ErrUnknownWorkspace) {
			t.Errorf("run --workspace %q = %v, want %v", name, err, cmd.ErrUnknownWorkspace)
		}
	}

	for _, name := range []string{"nothing", "a\tb", ""} {
		if err := runChelly(t, argHandoff, name); err == nil {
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

	if err := runChelly(t, argHandoff, "main"); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := []string{notes + ":" + notes, nixMount, notes + ":" + containerGhq + "/github.com/example/notes"}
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

func TestRunHandoff_RefusesClonesAnotherContainerWritesTo(t *testing.T) {
	root, notes := sessionFixture(t, `case "$1" in
image) echo abc123 ;;
ps) echo abc ;;
inspect) printf '["%s"]\n' "$BUSY_CLONE" ;;
*) exit 1 ;;
esac`)
	lib := makeClone(t, root, "github.com/acme/lib/fix")
	app := makeClone(t, root, "github.com/example/app/fix")
	got := captureExec(t)

	t.Setenv("BUSY_CLONE", app)
	cmd.SetBusyWait(t, 0)

	err := runChelly(t, argHandoff, "fix", "--profile", profileWeb)
	if !errors.Is(err, session.ErrBusy) || got.called {
		t.Fatalf("run = %v, started = %v, want %v", err, got.called, session.ErrBusy)
	}

	if _, err := os.Stat(os.Getenv(hookLogEnv)); !errors.Is(err, os.ErrNotExist) { //nolint:gosec // test-owned path
		t.Errorf("the pre_run hook ran before the refusal: %v", err)
	}

	message := err.Error()
	if !strings.HasSuffix(message, ": "+app) || strings.Contains(message, lib) || strings.Contains(message, notes) {
		t.Errorf("error = %q, want only %s", err, app)
	}
}

func TestRun_NamesTheSession(t *testing.T) { //nolint:paralleltest // sets env and cwd
	root, _ := sessionFixture(t, podmanIdleBody)
	lib := makeClone(t, root, "github.com/acme/lib/main")
	makeClone(t, root, "github.com/acme/lib/fix")
	got := captureExec(t)

	for _, run := range []struct {
		dir  string
		args []string
		want string
	}{
		{dir: lib, args: []string{argHandoff, "fix"}, want: "fix"},
		{dir: lib, args: []string{argHandoff, "main"}, want: "notes / notes"},
		{dir: lib, args: nil, want: "lib / main"},
		{dir: lib, args: []string{"--session-name", "review"}, want: "review"},
	} {
		t.Chdir(run.dir)

		if err := runChelly(t, run.args...); !errors.Is(err, errExecCaptured) {
			t.Fatalf("run %v = %v, want the captured exec", run.args, err)
		}

		if got.session != run.want || !strings.Contains(strings.Join(got.args, " "), "--env CHELLY_SESSION_NAME ") {
			t.Errorf("run %v: session = %q, args = %v, want %q passed on", run.args, got.session, got.args, run.want)
		}
	}

	if err := runChelly(t, "--session-name", ""); !errors.Is(err, cmd.ErrEmptySessionName) {
		t.Errorf("run --session-name '' = %v, want %v", err, cmd.ErrEmptySessionName)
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
func TestRun_CompletesHandoffProfileAndWorkspaceNames(t *testing.T) {
	root, _ := sessionFixture(t, podmanIdleBody)
	makeClone(t, root, "github.com/acme/lib/fix")
	makeClone(t, root, "github.com/example/app/fix")

	want := []string{"fix\tgithub.com/acme/lib, github.com/example/app", ":4"}
	if got := complete(t, argHandoff, "f"); !slices.Equal(got, want) {
		t.Errorf("handoff completion = %q, want %q", got, want)
	}

	wantProfiles := []string{"broken", config.DefaultProfile, "pull", profileWeb, ":4"}
	if got := complete(t, "--profile", ""); !slices.Equal(got, wantProfiles) {
		t.Errorf("profile completion = %q, want every profile", got)
	}

	if got := complete(t, "--workspace", "w"); !slices.Equal(got, []string{profileWeb, ":4"}) {
		t.Errorf("workspace completion = %q, want web", got)
	}
}
