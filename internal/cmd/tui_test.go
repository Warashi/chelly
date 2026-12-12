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
	"errors"
	"testing"

	"github.com/Warashi/chelly/internal/cmd"
)

func TestTUI_RefusesToRunWithoutATerminal(t *testing.T) {
	t.Parallel()

	rootCmd := cmd.NewRootCommand()
	rootCmd.SetArgs([]string{"tui"})

	if err := rootCmd.Execute(); !errors.Is(err, cmd.ErrNoTerminal) {
		t.Errorf("tui without a terminal = %v, want %v", err, cmd.ErrNoTerminal)
	}
}
