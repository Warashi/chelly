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

package progstatus_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Warashi/chelly/internal/progstatus"
)

const (
	prefix     = "\x1b]7501;"
	terminator = "\x1b\\"
)

// message returns the decoded msg of the single report in out.
func message(t *testing.T, out string) string {
	t.Helper()

	_, encoded, found := strings.Cut(strings.TrimSuffix(out, terminator), ":msg=")
	if !found {
		t.Fatalf("report %q has no msg", out)
	}

	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("msg of %q: %v", out, err)
	}

	return string(decoded)
}

func TestReporter_WritesEachStateAsOneReport(t *testing.T) {
	t.Parallel()

	const working = "state=working:app=chelly"

	msg := ":msg=" + base64.StdEncoding.EncodeToString([]byte("chelly build"))
	tests := map[string]struct {
		report func(progstatus.Reporter)
		want   string
	}{
		"working":  {func(r progstatus.Reporter) { r.Working("chelly build") }, working + msg},
		"progress": {func(r progstatus.Reporter) { r.Progress("chelly build", 40) }, working + ":progress=40" + msg},
		"done":     {func(r progstatus.Reporter) { r.Done("chelly build") }, "state=done:app=chelly" + msg},
		"error":    {func(r progstatus.Reporter) { r.Error("chelly build") }, "state=error:app=chelly" + msg},
		"clear":    {func(r progstatus.Reporter) { r.Clear() }, "state=clear"},
	}

	for name, test := range tests {
		var out bytes.Buffer

		test.report(progstatus.New(&out, "chelly"))

		if got, want := out.String(), prefix+test.want+terminator; got != want {
			t.Errorf("%s wrote %q, want %q", name, got, want)
		}
	}
}

func TestReporter_KeepsProgressWithinZeroToHundred(t *testing.T) {
	t.Parallel()

	for percent, want := range map[int]string{-1: ":progress=0:", 101: ":progress=100:"} {
		var out bytes.Buffer

		progstatus.New(&out, "chelly").Progress("x", percent)

		if !strings.Contains(out.String(), want) {
			t.Errorf("Progress(%d) wrote %q, want %q in it", percent, out.String(), want)
		}
	}
}

// A terminal discards a whole report whose msg holds a control character
// or is longer than 2048 bytes.
func TestReporter_SendsOnlyMessagesATerminalAccepts(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	progstatus.New(&out, "chelly").Error("exit status 1\n\tfatal: \x1b[31mbad\u0085\xff")

	if got, want := message(t, out.String()), "exit status 1  fatal:  [31mbad \uFFFD"; got != want {
		t.Errorf("msg = %q, want %q", got, want)
	}

	out.Reset()
	progstatus.New(&out, "chelly").Error(strings.Repeat("あ", 1000))

	if got := message(t, out.String()); len(got) != 2046 || !utf8.ValidString(got) {
		t.Errorf("msg is %d bytes, valid UTF-8 %t, want the 682 whole characters that fit 2048 bytes",
			len(got), utf8.ValidString(got))
	}
}
