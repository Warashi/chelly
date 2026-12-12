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
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/Warashi/chelly/internal/tui"
)

func press(code rune, text string, mod tea.KeyMod) tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: text, Mod: mod, Code: code, ShiftedCode: 0, BaseCode: 0, IsRepeat: false}
}

func TestQuitKeys(t *testing.T) {
	t.Parallel()

	for _, key := range []tea.KeyPressMsg{press('q', "q", 0), press('c', "", tea.ModCtrl)} {
		_, cmd := tui.New(tui.Options{Self: ""}).Update(key)
		if cmd == nil || cmd() != tea.Quit() {
			t.Errorf("%s did not quit", key)
		}
	}
}
