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
	"errors"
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

var tab = press(tea.KeyTab, "", 0)

type fixture struct {
	t      *testing.T
	owners []string
	list   string
	log    string
	// input is what the terminal reads during an operation.
	input string
	opts  tui.Options
}

// newFixture returns options running a fake chelly that records its calls
// and lists the clones of names in two repositories on branch main: the
// first name in the first one, the others in both. Calls with "failing"
// in them fail.
func newFixture(t *testing.T, names ...string) *fixture {
	t.Helper()

	dir := t.TempDir()
	fix := &fixture{
		t: t, owners: nil, list: filepath.Join(dir, "list.json"), log: filepath.Join(dir, "calls"), input: "\n",
		opts: tui.Options{
			Self: filepath.Join(dir, "chelly"), GH: "", Repo: "", GhqRoots: nil, Profiles: nil, Workspaces: nil, Exec: nil,
			StartAgent: nil,
		},
	}
	fix.opts.Exec = fix.runAtOnce

	for _, repo := range []string{"repo", "other"} {
		owner := filepath.Join(dir, repo)

		gitInit := exec.CommandContext(t.Context(), "git", "init", "-q", "-b", "main", owner) //nolint:gosec // test-owned
		if out, err := gitInit.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}

		fix.owners = append(fix.owners, owner)
	}

	fix.setList(names...)

	fix.opts.GH, fix.opts.GhqRoots = filepath.Join(dir, "gh"), []string{dir}

	for link, target := range map[string]string{fix.opts.Self: fakeChelly, fix.opts.GH: fakeGH} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	return fix
}

// setList lists the clones of names: the first name in the first
// repository, the others in both.
// fakeChelly records its calls in the directory it is linked from, and
// lists the clones there. It is written once before the tests: writing an
// executable while parallel tests fork can fail its exec with ETXTBSY.
var fakeChelly, fakeGH string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "chelly-tui")
	if err != nil {
		panic(err)
	}

	fakeChelly = filepath.Join(dir, "chelly")

	fakeGH = filepath.Join(dir, "gh")

	for path, script := range map[string]string{
		fakeChelly: "#!/bin/sh\nd=$(dirname \"$0\")\nprintf '%s|%s\\n' \"$PWD\" \"$*\" >> \"$d/calls\"\n" +
			"[ -z \"$CHELLY_HANDOFF_AGENT_CONTAINER\" ] || printf '%s\\n' \"$*\" >> \"$d/agent\"\n" +
			"[ \"$CHELLY_HANDOFF_AGENT_CONTAINER\" != gone ] || exit 4\n" +
			"case \"$*\" in 'handoff list --all --json') echo hook >&2; cat \"$d/list.json\" ;; *failing*) exit 3 ;; esac\n",
		fakeGH: "#!/bin/sh\ncat \"$(dirname \"$0\")/pulls.json\"\n",
	} {
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil { //nolint:gosec // an executable on purpose
			panic(err)
		}
	}

	code := m.Run()

	_ = os.RemoveAll(dir)

	os.Exit(code)
}

func (f *fixture) setList(names ...string) {
	f.t.Helper()

	var entries []handoff.Entry

	for i, name := range names {
		for j, owner := range f.owners {
			if i == 0 && j > 0 {
				break
			}

			clone := filepath.Join(filepath.Dir(owner), "clones", filepath.Base(owner), name)
			if err := os.MkdirAll(clone, 0o700); err != nil {
				f.t.Fatal(err)
			}

			entries = append(entries, handoff.Entry{
				Repo: "example.com/o/" + filepath.Base(owner), Owner: owner, Name: name, ID: name,
				Clone: clone, State: handoff.StateFetched,
				Head: "0123456789abcdef", Branch: "main", Dirty: 0, Base: "", RecordedBranch: "main",
			})
		}
	}

	out, err := json.Marshal(entries)
	if err != nil {
		f.t.Fatal(err)
	}

	writeFile(f.t, f.list, string(out), 0o600)
}

func writeFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

// runAtOnce stands in for the program: it runs the command right away
// with the input of the fixture on stdin.
func (f *fixture) runAtOnce(command tea.ExecCommand, done tea.ExecCallback) tea.Cmd {
	return func() tea.Msg {
		command.SetStdin(strings.NewReader(f.input))
		command.SetStdout(io.Discard)
		command.SetStderr(io.Discard)

		return done(command.Run())
	}
}

// settle feeds the messages of cmd back into model until none is left.
//
//nolint:ireturn // the model as bubbletea returns it
func settle(model tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return model
	}

	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, each := range batch {
			model = settle(model, each)
		}

		return model
	}

	if msg == nil {
		return model
	}

	return settle(model.Update(msg))
}

//nolint:ireturn // the model as bubbletea returns it
func (f *fixture) start() tea.Model {
	model := tui.New(f.opts)

	return settle(model, model.Init())
}

// calls returns the chelly calls other than listing, one per line.
func (f *fixture) calls() string {
	f.t.Helper()

	out, err := os.ReadFile(f.log)
	if err != nil {
		f.t.Fatal(err)
	}

	var calls []string

	for line := range strings.Lines(string(out)) {
		if !strings.HasSuffix(line, "|handoff list --all --json\n") {
			calls = append(calls, line)
		}
	}

	return strings.Join(calls, "")
}

func screen(model tea.Model) string {
	return model.View().Content
}

func TestQuitKeys(t *testing.T) {
	t.Parallel()

	for _, key := range []tea.KeyPressMsg{letter("q"), press('c', "", tea.ModCtrl)} {
		opts := tui.Options{
			Self: "", GH: "", Repo: "", GhqRoots: nil, Profiles: nil, Workspaces: nil, Exec: nil, StartAgent: nil,
		}

		_, cmd := tui.New(opts).Update(key)
		if cmd == nil || cmd() != tea.Quit() {
			t.Errorf("%s did not quit", key)
		}
	}
}

func TestListsNamesAndTheClonesOfEach(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "alpha", "topic")
	model := fix.start()

	got := screen(model)
	if strings.Count(got, "topic") != 1 || !strings.Contains(got, "example.com/o/repo example.com/o/other") {
		t.Errorf("names screen = %q, want topic once with both repositories", got)
	}

	model = settle(model.Update(letter("j")))
	model = settle(model.Update(tab))

	if got := screen(model); strings.Count(got, "topic") != 2 || !strings.Contains(got, "> example.com/o/repo   topic") {
		t.Errorf("clones screen = %q, want both topic clones with the first one selected", got)
	}
}

func TestOperatesOnEveryRepositoryOfANameOrOnOneClone(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic", "more")
	model := settle(fix.start().Update(letter("u")))

	model = settle(model.Update(tab))
	model, _ = model.Update(letter("j"))
	settle(model.Update(letter("s")))

	cwd, _ := os.Getwd()
	want := cwd + "|handoff update --repo " + fix.owners[0] + " --repo " + fix.owners[1] + " more\n" +
		cwd + "|handoff send --repo " + fix.owners[1] + " more\n"

	if got := fix.calls(); got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestFetchShowsTheLogAndOffersToTake(t *testing.T) {
	t.Parallel()

	for answer, take := range map[string]string{"y": " take %s topic\n", "f": " take %s topic --force\n", "n": ""} {
		fix := newFixture(t, "topic")
		repos := "--repo " + fix.owners[0]
		fetchAndLog := "handoff fetch " + repos + " topic\nhandoff log " + repos + " topic -p\n"

		if take != "" {
			take = "handoff" + fmt.Sprintf(take, repos)
		}

		fix.input = answer + "\n\n"
		model := settle(fix.start().Update(letter("f")))

		if got, want := withoutDirs(fix.calls()), fetchAndLog+take; got != want {
			t.Errorf("answer %s: calls = %q, want %q", answer, got, want)
		}

		if answer == "n" && !strings.Contains(screen(model), "fetch topic: cancelled") {
			t.Errorf("screen = %q, want the declined take", screen(model))
		}
	}
}

func TestOffersToTakeAfterAFailedFetch(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "failing")
	fix.input = "y\n\n"
	model := settle(fix.start().Update(letter("f")))

	for _, verb := range []string{"fetch", "log", "take"} {
		if !strings.Contains(fix.calls(), "handoff "+verb+" ") {
			t.Errorf("calls = %q, want %s", fix.calls(), verb)
		}
	}

	if got := screen(model); !strings.Contains(got, "fetch failing: exit status 3") {
		t.Errorf("screen = %q, want the failure", got)
	}
}

func TestRemoveAsksFirst(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.input = "f\n\n"
	settle(fix.start().Update(letter("x")))

	if got := withoutDirs(fix.calls()); got != "handoff remove --repo "+fix.owners[0]+" topic --force\n" {
		t.Errorf("calls = %q, want remove --force", got)
	}
}

func TestRunsANameAsASessionOrInOneClone(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Profiles, fix.opts.Workspaces = []string{"web", "work"}, []string{"notes"}
	model, _ := fix.start().Update(letter("r"))

	if got := screen(model); !strings.Contains(got, "p --profile  [(none)] web work") {
		t.Errorf("screen = %q, want the profiles with the default chosen", got)
	}

	for _, key := range []string{"p", "p", "w"} {
		model, _ = model.Update(letter(key))
	}

	model = settle(model.Update(letter("r")))
	model = settle(model.Update(tab))
	model, _ = model.Update(letter("r"))
	model, _ = model.Update(press(tea.KeyEscape, "", 0))
	model, _ = model.Update(letter("r"))
	settle(model.Update(letter("r")))

	cwd, _ := os.Getwd()
	clone := filepath.Join(filepath.Dir(fix.owners[0]), "clones", "repo", "topic")
	want := cwd + "|run --profile work --workspace notes --handoff topic\n" + clone + "|run\n"

	if got := fix.calls(); got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestListsTheRepositoriesWithTheirHandoffs(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "alpha", "topic")
	fix.opts.Repo = fix.owners[1]
	model := fix.start()
	model = settle(model.Update(tab))
	model = settle(model.Update(tab))

	got := screen(model)
	selected, other := "> "+"  "+fix.owners[1]+"  topic", fix.owners[0]+"   alpha topic"

	if !strings.Contains(got, selected) || !strings.Contains(got, other) {
		t.Errorf("screen = %q, want both repositories with their names and the starting one selected", got)
	}

	model = settle(model.Update(letter("f")))

	if fix.calls() != "" {
		t.Errorf("calls = %q, want none: fetch does not apply to repositories", fix.calls())
	}

	model = settle(model.Update(tab))
	if got := screen(model); !strings.Contains(got, "> alpha") {
		t.Errorf("screen = %q, want the names again", got)
	}
}

func TestCreatesANameInTheMarkedRepositories(t *testing.T) {
	t.Parallel()

	for key, then := range map[string]string{"c": "", "r": "|run --profile web --handoff new\n"} {
		fix := newFixture(t, "topic")
		fix.opts.Repo, fix.opts.Profiles, fix.input = fix.owners[0], []string{"web"}, "new\n\n"
		model := fix.start()
		model = settle(model.Update(tab))
		model = settle(model.Update(tab))

		for _, msg := range []tea.KeyPressMsg{press(tea.KeySpace, "space", 0), letter("k"), letter("k")} {
			model, _ = model.Update(msg)
		}

		if got := screen(model); !strings.Contains(got, "* "+fix.owners[0]) || strings.Contains(got, "* "+fix.owners[1]) {
			t.Fatalf("screen = %q, want the starting repository marked", got)
		}

		for _, msg := range []tea.KeyPressMsg{press(tea.KeySpace, "space", 0), letter("c"), letter("p")} {
			model, _ = model.Update(msg)
		}

		settle(model.Update(letter(key)))

		cwd, _ := os.Getwd()
		want := cwd + "|handoff create --repo " + fix.owners[1] + " --repo " + fix.owners[0] + " new\n"

		if then != "" {
			want += cwd + then
		}

		if got := fix.calls(); got != want {
			t.Errorf("%s: calls = %q, want %q", key, got, want)
		}
	}
}

func TestCreatesAPullRequestCloneAndRunsIt(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Repo = fix.owners[0]
	//nolint:gosmopolitan // a title with wide characters on purpose
	writeFile(t, filepath.Join(filepath.Dir(fix.opts.GH), "pulls.json"),
		`[{"number":7,"title":"レビュー対象","headRefName":"feat","isDraft":true,"author":{"login":"someone"}}]`, 0o600)

	model := fix.start()
	model = settle(model.Update(tab))
	model = settle(model.Update(tab))
	model = settle(model.Update(letter("p")))
	//nolint:gosmopolitan // the title given above
	if got := screen(model); !strings.Contains(got, "#7") || !strings.Contains(got, "レビュー対象") {
		t.Fatalf("screen = %q, want the pull request", got)
	}

	model, _ = model.Update(press(tea.KeyEnter, "", 0))
	settle(model.Update(letter("r")))

	cwd, _ := os.Getwd()
	want := cwd + "|handoff create --pr 7 --repo " + fix.owners[0] + " repo-pr-7\n" + cwd + "|run --handoff repo-pr-7\n"

	if got := fix.calls(); got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestKeepsThePickedRowAndHelpOnAShortScreen(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Repo = fix.owners[0]

	var pulls []string
	for number := 1; number <= 30; number++ {
		pulls = append(pulls, fmt.Sprintf(
			`{"number":%d,"title":"t","headRefName":"b","isDraft":false,"author":{"login":"a"}}`, number,
		))
	}

	writeFile(t, filepath.Join(filepath.Dir(fix.opts.GH), "pulls.json"), "["+strings.Join(pulls, ",")+"]", 0o600)

	model, _ := fix.start().Update(tea.WindowSizeMsg{Width: 80, Height: 10})
	model = settle(model.Update(tab))
	model = settle(model.Update(tab))
	model = settle(model.Update(letter("p")))

	for range 40 {
		model, _ = model.Update(press(tea.KeyDown, "", 0))
	}

	model, _ = model.Update(letter("k"))

	lines := strings.Split(screen(model), "\n")
	if len(lines) > 10 || !strings.Contains(screen(model), "> #29") || !strings.Contains(lines[len(lines)-1], "esc back") {
		t.Errorf("screen = %q, want at most 10 lines with #29 selected and the help", screen(model))
	}

	model, _ = model.Update(press(tea.KeyEscape, "", 0))

	if got := screen(model); !strings.Contains(got, "> "+"  "+fix.owners[0]) {
		t.Errorf("screen = %q, want the repositories back after esc", got)
	}
}

func TestKeepsTheSelectedRowWhenTheListChanges(t *testing.T) {
	t.Parallel()

	for _, moves := range [][]string{{"j"}, {"j", "k"}, nil} {
		fix := newFixture(t, "bbb", "topic")
		model := fix.start()
		want := "> bbb"

		for _, key := range moves {
			model, _ = model.Update(letter(key))
		}

		if len(moves)%2 == 1 {
			want = "> topic"
		}

		fix.setList("aaa", "bbb", "topic")

		model = settle(model.Update(letter("u")))

		if got := screen(model); !strings.Contains(got, want) {
			t.Errorf("after %v: screen = %q, want %q", moves, got, want)
		}
	}
}

func TestDoesNotRunWhatFailedToBeCreated(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.Repo, fix.input = fix.owners[0], "failing\n\n"
	model := fix.start()
	model = settle(model.Update(tab))
	model = settle(model.Update(tab))
	model, _ = model.Update(letter("c"))
	settle(model.Update(letter("r")))

	if got := withoutDirs(fix.calls()); got != "handoff create --repo "+fix.owners[0]+" failing\n" {
		t.Errorf("calls = %q, want only the failing create", got)
	}
}

func TestCleansAndCutsWhatItDraws(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "evil\x1b[2J名前が長いクローン") //nolint:gosmopolitan // wide characters on purpose
	model, _ := fix.start().Update(tea.WindowSizeMsg{Width: 20, Height: 10})

	for line := range strings.SplitSeq(screen(model), "\n") {
		line = strings.TrimSuffix(strings.TrimPrefix(line, reverse), resetStyle)
		if strings.ContainsRune(line, 0x1b) || runewidth.StringWidth(line) > 20 {
			t.Errorf("line %q has a control character or is wider than 20", line)
		}
	}
}

const (
	reverse    = "\x1b[7m"
	resetStyle = "\x1b[m"
)

func TestHighlightsOnlyTheSelectedRowAcrossTheWidth(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "alpha", "topic")
	model, _ := fix.start().Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	model, _ = model.Update(letter("j"))

	got := screen(model)
	if strings.Count(got, reverse) != 1 || !strings.Contains(got, reverse+"> topic") {
		t.Fatalf("screen = %q, want only the topic row highlighted", got)
	}

	for line := range strings.SplitSeq(got, "\n") {
		highlighted, ok := strings.CutPrefix(line, reverse)
		if ok && runewidth.StringWidth(strings.TrimSuffix(highlighted, resetStyle)) != 40 {
			t.Errorf("highlighted line %q does not fill the width", line)
		}
	}
}

// withoutDirs drops the directories the calls ran in.
func withoutDirs(calls string) string {
	var out strings.Builder

	for line := range strings.Lines(calls) {
		_, call, _ := strings.Cut(line, "|")
		out.WriteString(call)
	}

	return out.String()
}

func TestHandoffCommandsRunInTheStartedAgent(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.StartAgent = func() ([]string, error) { return []string{"CHELLY_HANDOFF_AGENT_CONTAINER=shared"}, nil }

	model := fix.start()
	model = settle(model.Update(letter("u")))
	model = settle(model.Update(letter("r")))
	settle(model.Update(letter("r")))

	out, err := os.ReadFile(filepath.Join(filepath.Dir(fix.log), "agent"))
	if err != nil {
		t.Fatal(err)
	}

	got := string(out)
	if !strings.HasPrefix(got, "handoff list --all --json\n") || !strings.Contains(got, "handoff update ") ||
		strings.Contains(got, "run ") {
		t.Errorf("commands given the agent = %q, want list and update, not run", got)
	}
}

func TestListsWithoutTheAgentWhenItFailsToStart(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.StartAgent = func() ([]string, error) {
		return nil, errors.New("image not found") //nolint:err113 // a test error
	}

	got := screen(fix.start())
	if !strings.Contains(got, "topic") || !strings.Contains(got, "image not found") {
		t.Errorf("screen = %q, want the list and why the agent did not start", got)
	}
}

func TestFindsTheRepositoriesWhenTheirViewIsShown(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	model := fix.start()

	late := filepath.Join(fix.opts.GhqRoots[0], "late")

	gitInit := exec.CommandContext(t.Context(), "git", "init", "-q", late) //nolint:gosec // test-owned
	if out, err := gitInit.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}

	model = settle(model.Update(tab))
	model = settle(model.Update(tab))

	if got := screen(model); !strings.Contains(got, late) {
		t.Errorf("screen = %q, want the repository created after the start", got)
	}
}

//nolint:ireturn // the model as bubbletea returns it
func typeText(model tea.Model, text string) tea.Model {
	for _, char := range text {
		model = settle(model.Update(press(char, string(char), 0)))
	}

	return model
}

func TestFiltersTheRowsAndOperatesOnTheShownOnes(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "alpha", "topic")
	model := fix.start()

	// The letters of take, update, and quit go into the filter.
	model = typeText(model, "/TOPx")
	model = settle(model.Update(press(tea.KeyBackspace, "", 0)))

	got := screen(model)
	if strings.Contains(got, "alpha") || !strings.Contains(got, "topic") || !strings.Contains(got, "/TOP_") {
		t.Errorf("screen while typing = %q, want topic only and the filter", got)
	}

	model = settle(model.Update(press(tea.KeyEnter, "", 0)))
	settle(model.Update(letter("u")))

	if got := fix.calls(); !strings.Contains(got, "handoff update ") || !strings.HasSuffix(got, " topic\n") ||
		strings.Count(got, "\n") != 1 {
		t.Errorf("calls = %q, want only the update of topic", got)
	}
}

func TestEscapeClearsTheFilter(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "alpha", "topic")

	for _, typing := range []bool{true, false} {
		model := typeText(fix.start(), "/año ")
		if got := screen(model); !strings.Contains(got, "no rows match /año ") {
			t.Errorf("screen = %q, want no rows for the filter", got)
		}

		if !typing {
			model = settle(model.Update(press(tea.KeyEnter, "", 0)))
		}

		model = settle(model.Update(press(tea.KeyEscape, "", 0)))
		if got := screen(model); !strings.Contains(got, "alpha") || strings.Contains(got, "/año") {
			t.Errorf("typing = %v: screen after esc = %q, want every row and no filter", typing, got)
		}
	}
}

func TestLeavesAnAgentThatFailsTheList(t *testing.T) {
	t.Parallel()

	fix := newFixture(t, "topic")
	fix.opts.StartAgent = func() ([]string, error) { return []string{"CHELLY_HANDOFF_AGENT_CONTAINER=gone"}, nil }

	model := fix.start()
	if got := screen(model); !strings.Contains(got, "topic") || !strings.Contains(got, "reading without it") {
		t.Errorf("screen = %q, want the list read without the agent", got)
	}

	settle(model.Update(letter("u")))

	out, err := os.ReadFile(filepath.Join(filepath.Dir(fix.log), "agent"))
	if err != nil {
		t.Fatal(err)
	}

	if got := string(out); got != "handoff list --all --json\n" {
		t.Errorf("commands given the agent = %q, want only the failed list", got)
	}
}
