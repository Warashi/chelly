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

package tui_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/handoff"
	"github.com/Warashi/chelly/internal/tui"
	"github.com/mattn/go-runewidth"
)

func press(code rune, text string, mod tea.KeyMod) tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: text, Mod: mod, Code: code, ShiftedCode: 0, BaseCode: 0, IsRepeat: false}
}

func letter(text string) tea.KeyPressMsg {
	return press([]rune(text)[0], text, 0)
}

type fixture struct {
	t     *testing.T
	owner string
	log   string
	opts  tui.Options
}

// newFixture returns options running a fake chelly that records its calls
// and lists one clone, named name, of a repository on branch main.
func newFixture(t *testing.T, name string) *fixture {
	t.Helper()

	dir := t.TempDir()
	owner := filepath.Join(dir, "owner")

	gitInit := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "main", owner) //nolint:gosec // test-owned
	if out, err := gitInit.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	entries, err := json.Marshal([]handoff.Entry{{
		Repo: "example.com/o/repo", Owner: owner, Name: name, ID: name, Clone: filepath.Join(dir, "clone"),
		State: handoff.StateFetched, Head: "0123456789abcdef", Branch: "main", Dirty: 0, Base: "", RecordedBranch: "main",
	}})
	if err != nil {
		t.Fatal(err)
	}

	list, log := filepath.Join(dir, "list.json"), filepath.Join(dir, "calls")
	writeFile(t, list, string(entries), 0o600)

	self := filepath.Join(dir, "chelly")
	writeFile(t, self, "#!/bin/sh\nprintf '%s|%s\\n' \"$PWD\" \"$*\" >> '"+log+"'\n"+
		"case \"$*\" in 'handoff list --all --json') echo hook >&2; cat '"+list+"' ;; *fail*) exit 3 ;; esac\n", 0o700)

	return &fixture{t: t, owner: owner, log: log, opts: tui.Options{Self: self, GH: "", Repo: "", Exec: runAtOnce}}
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

// runAtOnce stands in for the program: it runs the command right away with
// Enter waiting on stdin.
func runAtOnce(command tea.ExecCommand, done tea.ExecCallback) tea.Cmd {
	return func() tea.Msg {
		command.SetStdin(strings.NewReader("\n"))
		command.SetStdout(io.Discard)
		command.SetStderr(io.Discard)

		return done(command.Run())
	}
}

// settle feeds the messages of cmd back into model until none is left.
//
//nolint:ireturn // the model as bubbletea returns it
func settle(model tea.Model, cmd tea.Cmd) tea.Model {
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			break
		}

		model, cmd = model.Update(msg)
	}

	return model
}

//nolint:ireturn // the model as bubbletea returns it
func (f *fixture) start() tea.Model {
	model := tui.New(f.opts)

	return settle(model, model.Init())
}

func (f *fixture) calls() string {
	f.t.Helper()

	out, err := os.ReadFile(f.log)
	if err != nil {
		f.t.Fatal(err)
	}

	return string(out)
}

func screen(model tea.Model) string {
	return model.View().Content
}

func TestQuitKeys(t *testing.T) {
	t.Parallel()

	for _, key := range []tea.KeyPressMsg{letter("q"), press('c', "", tea.ModCtrl)} {
		_, cmd := tui.New(tui.Options{Self: "", GH: "", Repo: "", Exec: nil}).Update(key)
		if cmd == nil || cmd() != tea.Quit() {
			t.Errorf("%s did not quit", key)
		}
	}
}

func TestListsClonesAndRunsOperationsInTheirRepository(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	model := fix.start()

	if got := screen(model); !strings.Contains(got, "topic") || !strings.Contains(got, "fetched") {
		t.Fatalf("screen = %q, want the clone and its state", got)
	}

	model, cmd := model.Update(letter("f"))
	if _, again := model.Update(letter("u")); again != nil {
		t.Error("another operation started while fetch was running")
	}

	settle(model, cmd)

	if want := fix.owner + "|handoff fetch topic\n"; !strings.Contains(fix.calls(), want) {
		t.Errorf("calls = %q, want %q", fix.calls(), want)
	}
}

func TestTakeAsksWithTheTargetBranchFirst(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	model, _ := fix.start().Update(letter("t"))

	if got := screen(model); !strings.Contains(got, "onto main of "+fix.owner) {
		t.Errorf("screen = %q, want the branch and repository take commits onto", got)
	}

	model, cmd := model.Update(letter("n"))
	if cmd != nil || strings.Contains(fix.calls(), "take") {
		t.Fatal("take ran although it was declined")
	}

	model, _ = model.Update(letter("T"))
	settle(model.Update(letter("y")))

	if want := fix.owner + "|handoff take topic --force\n"; !strings.Contains(fix.calls(), want) {
		t.Errorf("calls = %q, want %q", fix.calls(), want)
	}
}

func TestShowsFailuresAndOutput(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "fail")
	model := settle(fix.start().Update(letter("s")))

	if got := screen(model); !strings.Contains(got, "send fail: exit status 3") {
		t.Errorf("screen = %q, want the failure of send", got)
	}
}

func TestCleansAndCutsWhatItDraws(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "evil\x1b[2J名前が長いクローン") //nolint:gosmopolitan // wide characters on purpose
	model, _ := fix.start().Update(tea.WindowSizeMsg{Width: 20, Height: 10})

	for line := range strings.SplitSeq(screen(model), "\n") {
		if strings.ContainsRune(line, 0x1b) || runewidth.StringWidth(line) > 20 {
			t.Errorf("line %q has a control character or is wider than 20", line)
		}
	}
}

func TestCreatesACloneFromAPullRequest(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Repo = fix.owner
	fix.opts.GH = filepath.Join(t.TempDir(), "gh")
	//nolint:gosmopolitan // a title with wide characters on purpose
	writeFile(t, fix.opts.GH, "#!/bin/sh\n"+
		"echo '[{\"number\":7,\"title\":\"レビュー対象\",\"headRefName\":\"feat\",\"isDraft\":true,"+
		"\"author\":{\"login\":\"someone\"}}]'\n", 0o700)

	model := settle(fix.start().Update(letter("p")))
	//nolint:gosmopolitan // the title given above
	if got := screen(model); !strings.Contains(got, "#7") || !strings.Contains(got, "レビュー対象") {
		t.Fatalf("screen = %q, want the pull request", got)
	}

	settle(model.Update(press(tea.KeyEnter, "", 0)))

	if want := fix.owner + "|handoff create --pr 7\n"; !strings.Contains(fix.calls(), want) {
		t.Errorf("calls = %q, want %q", fix.calls(), want)
	}
}

func TestKeepsTheSelectedRowAndHelpOnAShortScreen(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Repo = fix.owner
	fix.opts.GH = filepath.Join(t.TempDir(), "gh")

	var pulls []string
	for number := 1; number <= 30; number++ {
		pulls = append(pulls, fmt.Sprintf(
			`{"number":%d,"title":"t","headRefName":"b","isDraft":false,"author":{"login":"a"}}`, number,
		))
	}

	writeFile(t, fix.opts.GH, "#!/bin/sh\necho '["+strings.Join(pulls, ",")+"]'\n", 0o700)

	model, _ := fix.start().Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	model = settle(model.Update(letter("p")))

	for range 40 {
		model, _ = model.Update(press(tea.KeyDown, "", 0))
	}

	model, _ = model.Update(letter("k"))

	lines := strings.Split(screen(model), "\n")
	if len(lines) > 10 || !strings.Contains(screen(model), "> #29") || !strings.Contains(lines[len(lines)-1], "esc back") {
		t.Errorf("screen = %q, want at most 10 lines with #29 selected and the help", screen(model))
	}

	model, _ = model.Update(press(tea.KeyUp, "", 0))
	model, _ = model.Update(press(tea.KeyEscape, "", 0))

	if got := screen(model); !strings.Contains(got, "> example.com/o/repo") {
		t.Errorf("screen = %q, want the list back after esc", got)
	}
}
