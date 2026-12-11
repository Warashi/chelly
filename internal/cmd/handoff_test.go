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
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/cmd"
)

// execAfterImage is a fake runtime body: it reports the image as present and
// runs the command after the image name on the host.
const execAfterImage = `case "$1" in image) echo abc123; exit 0;; esac
while [ "$1" != "chelly:latest" ]; do shift; done
shift
exec "$@"`

// newHandoffRepo returns a workspace root and an owner repository with one
// commit below a ghq root.
func newHandoffRepo(t *testing.T) (string, string) {
	t.Helper()

	tmp := t.TempDir()
	root := filepath.Join(tmp, "workspaces")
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

func TestHandoffCreate_RunsTheAgentInTheWorkspaceRootWithoutOwnerSecrets(t *testing.T) {
	podman, logFile := fakePodman(t, execAfterImage)
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"`)

	for name, value := range map[string]string{
		"XDG_CONFIG_HOME":     configHome,
		"CHELLY_INHERIT_ENV":  "SSH_AUTH_SOCK,TERM",
		"SSH_AUTH_SOCK":       "/owner/agent.sock",
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Owner",
		"GIT_AUTHOR_EMAIL":    "owner@example.invalid",
		"GIT_COMMITTER_NAME":  "Owner",
		"GIT_COMMITTER_EMAIL": "owner@example.invalid",
	} {
		t.Setenv(name, value)
	}

	root, owner := newHandoffRepo(t)
	t.Setenv("CHELLY_HANDOFF_WORKSPACES", root)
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
	for _, want := range []string{"--workdir " + root, "--env TERM", "bash -euc"} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}

	for _, unwanted := range []string{"--tty", "--env SSH_AUTH_SOCK"} {
		if strings.Contains(calls, unwanted) {
			t.Errorf("calls contain %q:\n%s", unwanted, calls)
		}
	}
}
