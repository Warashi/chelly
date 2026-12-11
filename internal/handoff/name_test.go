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

package handoff_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Warashi/chelly/internal/handoff"
)

func TestIDKeepsPortableNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"main", "feat-1", "v1.2_rc", "A9"} {
		got, err := handoff.ID(name)
		if err != nil {
			t.Fatalf("ID(%q): %v", name, err)
		}

		if got != name {
			t.Errorf("ID(%q) = %q, want the name itself", name, got)
		}
	}
}

func TestIDHexEncodesOtherNames(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"feat/topic":   "x-666561742f746f706963",
		"x-1":          "x-782d31",
		"a..b":         "x-612e2e62",
		"ref.lock":     "x-7265662e6c6f636b",
		"end.":         "x-656e642e",
		".hidden":      "x-2e68696464656e",
		"\u65e5\u672c": "x-e697a5e69cac",
	}

	for name, want := range cases {
		got, err := handoff.ID(name)
		if err != nil {
			t.Fatalf("ID(%q): %v", name, err)
		}

		if got != want {
			t.Errorf("ID(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestIDRejectsUnusableNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"", "a\nb", "tab\there", strings.Repeat("/", 100)} {
		if _, err := handoff.ID(name); !errors.Is(err, handoff.ErrInvalidName) {
			t.Errorf("ID(%q) error = %v, want ErrInvalidName", name, err)
		}
	}
}

func TestNameInvertsID(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"main", "feat/topic", "x-1", "\u65e5\u672c"} {
		handoffID, err := handoff.ID(name)
		if err != nil {
			t.Fatalf("ID(%q): %v", name, err)
		}

		got, err := handoff.Name(handoffID)
		if err != nil {
			t.Fatalf("Name(%q): %v", handoffID, err)
		}

		if got != name {
			t.Errorf("Name(ID(%q)) = %q", name, got)
		}
	}
}

func TestNameRejectsIDsThatIDDoesNotProduce(t *testing.T) {
	t.Parallel()

	// "x-6d61696e" decodes to "main", whose ID is "main" itself.
	for _, id := range []string{"x-6d61696e", "x-", "x-zz", "a/b", "x-0a"} {
		if _, err := handoff.Name(id); !errors.Is(err, handoff.ErrNotID) {
			t.Errorf("Name(%q) error = %v, want ErrNotID", id, err)
		}
	}
}
