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
	"encoding/base64"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/cmd"
)

// statusReports returns the OSC 7501 reports in out, each as its pairs with
// the msg decoded.
func statusReports(t *testing.T, out string) []string {
	t.Helper()

	var reports []string

	for report := range strings.SplitSeq(out, "\x1b\\") {
		if report == "" {
			continue
		}

		pairs, found := strings.CutPrefix(report, "\x1b]7501;")
		if !found {
			t.Fatalf("%q is not an OSC 7501 report", report)
		}

		if head, encoded, found := strings.Cut(pairs, ":msg="); found {
			msg, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatalf("msg of %q: %v", report, err)
			}

			pairs = head + ":msg=" + string(msg)
		}

		reports = append(reports, pairs)
	}

	return reports
}

// runWithStatus executes chelly args... and returns the reports it wrote
// to the terminal.
func runWithStatus(t *testing.T, args ...string) ([]string, error) {
	t.Helper()

	var terminal bytes.Buffer

	cmd.SetStatusOut(t, &terminal)

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs(args)

	err := rootCmd.Execute()

	return statusReports(t, terminal.String()), err
}

func setPodman(t *testing.T, body string) {
	t.Helper()

	podman, _ := fakePodman(t, body)
	configHome := t.TempDir()
	writeConfigFile(t, filepath.Join(configHome, "chelly"), `container_cmd = "`+podman+`"`)

	t.Setenv("XDG_CONFIG_HOME", configHome)
}

//nolint:paralleltest // setPodman sets the environment
func TestBuild_ReportsWorkingThenDone(t *testing.T) {
	setPodman(t, "exit 0")

	got, err := runWithStatus(t, "build")
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}

	want := []string{"state=working:app=chelly:msg=chelly build", "state=done:app=chelly:msg=chelly build"}
	if !slices.Equal(got, want) {
		t.Errorf("reports = %q, want %q", got, want)
	}
}

//nolint:paralleltest // setPodman sets the environment
func TestBuild_ReportsTheErrorOfAFailedBuild(t *testing.T) {
	setPodman(t, "exit 1")

	got, err := runWithStatus(t, "build")
	if err == nil {
		t.Fatal("Execute returned nil")
	}

	want := []string{
		"state=working:app=chelly:msg=chelly build",
		"state=error:app=chelly:msg=chelly build: running container: exit status 1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("reports = %q, want %q", got, want)
	}
}

//nolint:paralleltest // twoRepoTopic sets the environment
func TestHandoff_ReportsHowManyTargetsAreDone(t *testing.T) {
	twoRepoTopic(t)

	got, err := runWithStatus(t, handoffCommand, "send", "--every-repo", topicName)
	if err != nil {
		t.Fatalf("Execute = %v", err)
	}

	want := []string{
		"state=working:app=chelly:msg=chelly handoff send",
		"state=working:app=chelly:progress=0:msg=chelly handoff send (1/2)",
		"state=working:app=chelly:progress=50:msg=chelly handoff send (2/2)",
		"state=done:app=chelly:msg=chelly handoff send",
	}
	if !slices.Equal(got, want) {
		t.Errorf("reports = %q, want %q", got, want)
	}

	// Neither clone has commits to fetch.
	got, err = runWithStatus(t, handoffCommand, "fetch", "--every-repo", topicName)
	if err == nil {
		t.Fatal("fetch without commits succeeded")
	}

	if last := got[len(got)-1]; last != "state=error:app=chelly:msg=chelly handoff fetch: some handoffs failed: 2 of 2" {
		t.Errorf("last report = %q, want the error", last)
	}
}

// The container keeps the process of run, which therefore never reports that
// it ended: a report left on the terminal would stay for the whole session.
//
//nolint:paralleltest // setPodman sets the environment
func TestRun_ClearsItsReportBeforeTheContainerTakesOver(t *testing.T) {
	setPodman(t, "echo abc123")
	t.Chdir(t.TempDir())

	var (
		terminal bytes.Buffer
		atExec   []string
	)

	cmd.SetStatusOut(t, &terminal)
	cmd.SetExecContainer(t, func(string, []string) error {
		atExec = statusReports(t, terminal.String())

		return nil
	})

	if err := runChelly(t); err != nil {
		t.Fatalf("Execute = %v", err)
	}

	if want := []string{"state=working:app=chelly:msg=chelly run", "state=clear"}; !slices.Equal(atExec, want) {
		t.Errorf("reports at exec = %q, want %q", atExec, want)
	}

	if got := statusReports(t, terminal.String()); !slices.Equal(got, atExec) {
		t.Errorf("reports = %q, want none after exec", got)
	}
}

//nolint:paralleltest // setPodman sets the environment
func TestRun_ReportsTheErrorThatKeptTheContainerFromStarting(t *testing.T) {
	setPodman(t, "exit 0")

	got, err := runWithStatus(t, cmdRun)
	if err == nil {
		t.Fatal("Execute returned nil")
	}

	if len(got) != 2 || !strings.HasPrefix(got[1], "state=error:app=chelly:msg=chelly run: checking image: ") {
		t.Errorf("reports = %q, want working and the error of the image check", got)
	}
}
