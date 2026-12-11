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

package handoff

import (
	"context"
	"embed"
	"fmt"
	"io"
)

//go:embed scripts/*.sh
var scripts embed.FS

// Agent runs a bash script on the agent side, where the workspace root is
// reachable, and never on the owner's side. args are passed as the script's
// positional parameters. A nil stdin must read as empty, never as a terminal:
// a runtime that attaches a terminal it was not given can hang.
type Agent interface {
	Run(ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer) error
}

// runScript runs the named script behind the shared prelude, which receives
// the workspace root and the clone path before the script's own arguments.
func (h *Handoffs) runScript(
	ctx context.Context, name, workspace string, args []string, stdin io.Reader, stdout io.Writer,
) error {
	prelude, err := scripts.ReadFile("scripts/prelude.sh")
	if err != nil {
		return fmt.Errorf("reading prelude: %w", err)
	}

	body, err := scripts.ReadFile("scripts/" + name + ".sh")
	if err != nil {
		return fmt.Errorf("reading %s script: %w", name, err)
	}

	scriptArgs := append([]string{h.Root, workspace}, args...)
	if err := h.Agent.Run(ctx, string(prelude)+string(body), scriptArgs, stdin, stdout); err != nil {
		return fmt.Errorf("agent %s in %s: %w", name, workspace, err)
	}

	return nil
}
