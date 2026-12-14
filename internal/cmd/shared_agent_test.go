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
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Warashi/chelly/internal/cmd"
)

// execInContainer is a fake runtime body: run starts the command after the
// image on the host, as the container, and exec runs the command after the
// container name.
const execInContainer = `case "$1" in
image) echo abc123; exit 0;;
exec) shift 5; exec "$@";;
esac
while [ "$1" != "chelly:latest" ]; do shift; done
shift
exec "$@"`

func TestSharedAgent_RunsTheScriptsOfHandoffCommandsInOneContainer(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "pre_run")
	calls := setHandoffEnvWith(t, execInContainer, `[profiles.handoff]
pre_run = [["sh", "-c", "echo x >> `+marker+`"]]`)
	root, owner := newHandoffRepo(t)

	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	env, stop, err := cmd.StartSharedAgent(t.Context())
	if err != nil {
		t.Fatalf("StartSharedAgent: %v", err)
	}

	t.Cleanup(stop)

	name, value, _ := strings.Cut(env[0], "=")
	t.Setenv(name, value)

	for _, args := range [][]string{{"create", topicName}, {"list", "--all", "--json"}} {
		if out, err := runHandoff(t, args...); err != nil {
			t.Fatalf("handoff %v: %v\n%s", args, err, out)
		}
	}

	log, hooks := readFile(t, calls), readFile(t, marker)
	runs := len(regexp.MustCompile("(?m)^run ").FindAllString(log, -1))
	execs := strings.Count(log, " "+value+" bash ")

	if runs != 1 || execs < 2 || hooks != "x\n" {
		t.Errorf("runs = %d, script execs = %d, pre_run = %q; want one run and one pre_run for every script\n%s",
			runs, execs, hooks, log)
	}
}

func TestHandoffAgent_KeepsTheAgentForOtherCommandsUntilStdinCloses(t *testing.T) {
	calls := setHandoffEnvWith(t, execInContainer, "")
	root, owner := newHandoffRepo(t)

	t.Setenv("CHELLY_HANDOFF_ROOT", root)
	t.Chdir(owner)

	stdin, closeStdin := io.Pipe()
	stdout, writeStdout := io.Pipe()

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetIn(stdin)
	rootCmd.SetOut(writeStdout)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs([]string{handoffCommand, "agent"})

	done := make(chan error, 1)

	go func() {
		done <- rootCmd.Execute()

		_ = writeStdout.Close()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("reading the environment: %v", err)
	}

	name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
	if !ok || name != "CHELLY_HANDOFF_AGENT_CONTAINER" || value == "" {
		t.Fatalf("printed %q, want CHELLY_HANDOFF_AGENT_CONTAINER=<container>", line)
	}

	t.Setenv(name, value)

	if out, err := runHandoff(t, "list", "--all", "--json"); err != nil {
		t.Fatalf("handoff list: %v\n%s", err, out)
	}

	_ = closeStdin.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("handoff agent: %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("handoff agent did not end with stdin")
	}

	if log := readFile(t, calls); !strings.Contains(log, " "+value+" bash ") {
		t.Errorf("runtime calls = %q, want list run in %s", log, value)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	out, err := os.ReadFile(path) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}

	return string(out)
}
