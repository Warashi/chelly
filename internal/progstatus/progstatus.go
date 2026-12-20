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

// Package progstatus reports what a program is doing to its terminal with
// OSC 7501, the Program Status Protocol.
package progstatus

import (
	"encoding/base64"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxMessage is the longest decoded msg, in bytes, a terminal accepts.
const maxMessage = 2048

// Reporter writes the reports of one program. It never asks the terminal
// whether it knows the protocol: the answer would arrive on stdin, which
// belongs to the program the caller runs, and the protocol lets a program
// report without asking because terminals ignore the OSCs they do not know.
type Reporter struct {
	out io.Writer
	app string
}

// New returns a Reporter that writes to out, the terminal, as the program app.
func New(out io.Writer, app string) Reporter {
	return Reporter{out: out, app: app}
}

// Working reports that the program runs, without saying how far it is.
func (r Reporter) Working(msg string) {
	r.report("working", "", msg)
}

// Progress reports that the program runs and is percent of the way.
func (r Reporter) Progress(msg string, percent int) {
	r.report("working", ":progress="+strconv.Itoa(min(max(percent, 0), 100)), msg) //nolint:mnd // percent
}

// Done reports that the program finished; the report outlives the program.
func (r Reporter) Done(msg string) {
	r.report("done", "", msg)
}

// Error reports that the program failed; the report outlives the program.
func (r Reporter) Error(msg string) {
	r.report("error", "", msg)
}

// Clear removes every report on the terminal.
func (r Reporter) Clear() {
	r.write("state=clear")
}

// report replaces the report of the program, so it repeats app every time.
func (r Reporter) report(state, progress, msg string) {
	encoded := base64.StdEncoding.EncodeToString([]byte(oneLine(msg)))
	r.write("state=" + state + ":app=" + r.app + progress + ":msg=" + encoded)
}

func (r Reporter) write(pairs string) {
	_, _ = io.WriteString(r.out, "\x1b]7501;"+pairs+"\x1b\\")
}

// oneLine makes msg a text the terminal accepts: without control characters
// and at most maxMessage bytes of whole characters.
func oneLine(msg string) string {
	line := strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return ' '
		}

		return char
	}, msg)

	for len(line) > maxMessage {
		_, size := utf8.DecodeLastRuneInString(line)
		line = line[:len(line)-size]
	}

	return line
}
