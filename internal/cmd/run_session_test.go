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
	containerGhq = "/home/user/ghq"
	profileEnv   = "CHELLY_AGENT_PROFILE"
	hookLogEnv   = "HOOK_LOG"
	busyEnv      = "BUSY_CLONE"
	profileWeb   = "web"
	nixMount     = "/nix:/nix:ro"
	argHandoff   = "--handoff"
	notesPath    = "github.com/example/notes"
	libPath      = "github.com/acme/lib"
	notesWorkdir = "--workdir " + containerGhq + "/" + notesPath
	notesName    = "notes / notes"
	nameFix      = "fix"
	falseValue   = "false"
	// podmanAgentBody answers the image check and, with $BUSY_CLONE set, lists
	// a container labeled with it; run starts the command after the image on
	// the host, standing in for the agent container the clones are listed in.
	podmanAgentBody = `case "$1" in
image) echo abc123; exit 0;;
ps) [ -z "$BUSY_CLONE" ] || echo abc; exit 0;;
inspect) printf '["%s"]\n' "$BUSY_CLONE"; exit 0;;
esac
while [ "$1" != "chelly:latest" ]; do shift; done
shift
exec "$@"`
)

// recordingHook prints to stdout, which must not reach chelly's, and records
// what a pre_run command sees in $HOOK_LOG.
const recordingHook = `echo hook output; printf "%s|%s|%s|%s|%s|%s" ` +
	`"$CHELLY_AGENT_PROFILE" "$CHELLY_SESSION_NAME" "$CHELLY_RUN_MOUNTS" "$CHELLY_RUN_CLONES" ` +
	`"$CHELLY_HANDOFF_VOLUME" "$(pwd -P)" >"$HOOK_LOG"`

var errExecCaptured = errors.New("exec captured")

type launch struct {
	args    []string
	session string
	called  bool
}

// sessionFixture configures chelly not to mount the current directory, with
// a handoff root standing in for the volume, a notes clone always mounted, a
// web workspace, and profiles: default, web with a hook that records what it
// sees in $HOOK_LOG, and broken with a failing hook. It returns the root.
func sessionFixture(t *testing.T, podmanBody string) string {
	t.Helper()

	podman, _ := fakePodman(t, podmanBody)

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	makeClone(t, root, notesPath+"/notes")
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `
container_cmd = "`+podman+`"
mount_cwd = false
additional_mounts = ["`+nixMount+`"]
handoff_root = "`+root+`"
handoff_volume = "handoff"
handoff_ghq_root = "`+containerGhq+`"
handoff_always = ["`+notesPath+`/notes"]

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
	t.Setenv(busyEnv, "")
	t.Chdir(t.TempDir())

	return root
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
	return optionValues(args, "--volume")
}

func optionValues(args []string, option string) []string {
	var values []string

	for i, arg := range args {
		if arg == option && i+1 < len(args) {
			values = append(values, args[i+1])
		}
	}

	return values
}

// cloneMount is the --mount value of a clone of the handoff volume.
func cloneMount(project, handoffID string) string {
	return "type=volume,src=handoff,dst=" + containerGhq + "/" + project + ",subpath=" + project + "/" + handoffID
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_WithoutAHandoffWorksInTheAlwaysMountedClone(t *testing.T) {
	root := sessionFixture(t, podmanAgentBody)
	makeClone(t, root, libPath+"/fix")
	got := captureExec(t)

	if err := runChelly(t); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if mounts := optionValues(got.args, "--mount"); !slices.Equal(mounts, []string{cloneMount(notesPath, "notes")}) {
		t.Errorf("--mount = %v, want only the notes clone", mounts)
	}

	if !slices.Equal(volumes(got.args), []string{nixMount}) {
		t.Errorf("--volume = %v, want no current directory", volumes(got.args))
	}

	joined := strings.Join(got.args, " ")
	if !strings.Contains(joined, notesWorkdir) || strings.Contains(joined, container.ClonesLabel) {
		t.Errorf("args = %v, want the notes clone as workdir and no clone label", got.args)
	}

	if got.session != notesName {
		t.Errorf("session = %q, want the notes clone", got.session)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRunHandoff_MountsTheClonesAfterTheConfigAndWorkspaceMounts(t *testing.T) {
	root := sessionFixture(t, podmanAgentBody)
	lib := makeClone(t, root, libPath+"/fix")
	makeClone(t, root, "github.com/example/notes/fix")
	got := captureExec(t)

	err := runChelly(t, argHandoff, "fix", "--profile", profileWeb, "--workspace", profileWeb, "--", "claude", "--resume")
	if !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	binds := []string{nixMount, "/web.json:/etc/managed.json:ro"}
	if mounts := volumes(got.args); !slices.Equal(mounts, binds) {
		t.Errorf("--volume = %v, want %v", mounts, binds)
	}

	wantMounts := []string{cloneMount(notesPath, "notes"), cloneMount(libPath, "fix")}
	if mounts := optionValues(got.args, "--mount"); !slices.Equal(mounts, wantMounts) {
		t.Errorf("--mount = %v, want %v", mounts, wantMounts)
	}

	if tail := got.args[len(got.args)-2:]; !slices.Equal(tail, []string{"claude", "--resume"}) {
		t.Errorf("command = %v, want claude --resume", tail)
	}

	if !strings.Contains(strings.Join(got.args, " "), notesWorkdir) || network(got.args) != profileWeb {
		t.Errorf("args = %v, want the notes clone as workdir and the web network", got.args)
	}

	label := container.ClonesLabel + `=["` + lib + `"]`
	if !slices.Contains(got.args, label) {
		t.Errorf("args = %v, want the label %s", got.args, label)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	wantHook := strings.Join([]string{
		profileWeb, nameFix, strings.Join(binds, ","), notesPath + "/notes," + libPath + "/fix", "handoff", cwd,
	}, "|")
	if log := hookLog(t); log != wantHook {
		t.Errorf("hook saw %q, want %q", log, wantHook)
	}
}

func TestRun_PassesFlagsAfterTheCommandToIt(t *testing.T) {
	sessionFixture(t, podmanAgentBody)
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
	sessionFixture(t, podmanAgentBody)
	got := captureExec(t)

	if err := runChelly(t, "--profile", profileWeb); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if mounts := volumes(got.args); !slices.Equal(mounts, []string{nixMount}) || network(got.args) != profileWeb {
		t.Errorf("--profile web: args = %v, want no added mounts and the web network", got.args)
	}

	if err := runChelly(t, "--workspace", profileWeb); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	want := []string{nixMount, "/web.json:/etc/managed.json:ro"}
	if mounts := volumes(got.args); !slices.Equal(mounts, want) || network(got.args) != config.DefaultProfile {
		t.Errorf("--workspace web: args = %v, want the web mounts and the default network", got.args)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRun_RefusesUnknownProfilesFailingHooksAndHandoffs(t *testing.T) {
	sessionFixture(t, podmanAgentBody)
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
func TestRun_RefusesAMissingAlwaysMountedClone(t *testing.T) {
	root := sessionFixture(t, podmanAgentBody)
	got := captureExec(t)

	if err := os.RemoveAll(filepath.Join(root, notesPath)); err != nil {
		t.Fatal(err)
	}

	if err := runChelly(t); !errors.Is(err, session.ErrNoClone) || got.called {
		t.Errorf("run = %v, started = %v, want %v", err, got.called, session.ErrNoClone)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRunHandoff_DefaultBranchNamesStartWithoutTheirClones(t *testing.T) {
	root := sessionFixture(t, podmanAgentBody)
	makeClone(t, root, libPath+"/main")
	got := captureExec(t)

	if err := runChelly(t, argHandoff, "main"); !errors.Is(err, errExecCaptured) {
		t.Fatalf("run = %v, want the captured exec", err)
	}

	if mounts := optionValues(got.args, "--mount"); !slices.Equal(mounts, []string{cloneMount(notesPath, "notes")}) {
		t.Errorf("--mount = %v, want only the notes clone", mounts)
	}
}

//nolint:paralleltest // sessionFixture sets the environment and the working directory
func TestRunHandoff_DoesNotStartWhenRunningContainersAreUnknown(t *testing.T) {
	root := sessionFixture(t, strings.Replace(podmanAgentBody, `ps) [ -z "$BUSY_CLONE" ] || echo abc; exit 0;;`,
		"ps) exit 125;;", 1))
	makeClone(t, root, libPath+"/fix")
	got := captureExec(t)

	if err := runChelly(t, argHandoff, "fix"); err == nil || got.called {
		t.Errorf("run = %v, started = %v, want a refusal", err, got.called)
	}
}

func TestRunHandoff_RefusesClonesAnotherContainerWritesTo(t *testing.T) {
	root := sessionFixture(t, podmanAgentBody)
	lib := makeClone(t, root, libPath+"/fix")
	app := makeClone(t, root, "github.com/example/app/fix")
	got := captureExec(t)

	t.Setenv(busyEnv, app)
	cmd.SetBusyWait(t, 0)

	err := runChelly(t, argHandoff, "fix", "--profile", profileWeb)
	if !errors.Is(err, session.ErrBusy) || got.called {
		t.Fatalf("run = %v, started = %v, want %v", err, got.called, session.ErrBusy)
	}

	if _, err := os.Stat(os.Getenv(hookLogEnv)); !errors.Is(err, os.ErrNotExist) { //nolint:gosec // test-owned path
		t.Errorf("the pre_run hook ran before the refusal: %v", err)
	}

	if message := err.Error(); !strings.HasSuffix(message, ": "+app) || strings.Contains(message, lib) {
		t.Errorf("error = %q, want only %s", err, app)
	}
}

func TestRun_NamesTheSession(t *testing.T) { //nolint:paralleltest // sets env and cwd
	root := sessionFixture(t, podmanAgentBody)
	makeClone(t, root, libPath+"/main")
	makeClone(t, root, libPath+"/fix")
	got := captureExec(t)

	repo := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Chdir(repo)

	for _, run := range []struct {
		mountCwd string
		args     []string
		want     string
	}{
		{mountCwd: falseValue, args: []string{argHandoff, "fix"}, want: "fix"},
		{mountCwd: falseValue, args: []string{argHandoff, "main"}, want: notesName},
		{mountCwd: falseValue, args: nil, want: notesName},
		{mountCwd: "true", args: nil, want: "app"},
		{mountCwd: falseValue, args: []string{"--session-name", "review"}, want: "review"},
	} {
		t.Setenv("CHELLY_MOUNT_CWD", run.mountCwd)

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
	root := sessionFixture(t, podmanAgentBody)
	makeClone(t, root, libPath+"/fix")
	makeClone(t, root, "github.com/example/app/fix")
	makeClone(t, root, notesPath+"/only-notes")

	want := []string{"fix\t" + libPath + ", github.com/example/app", ":4"}
	if got := complete(t, argHandoff, ""); !slices.Equal(got, want) {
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
