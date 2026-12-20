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

package cmd

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/Warashi/chelly/internal/config"
)

// SetExecContainer replaces the exec of the container runtime for the test.
func SetExecContainer(t *testing.T, exec func(string, []string) error) {
	t.Helper()

	previous := execContainer
	execContainer = exec

	t.Cleanup(func() { execContainer = previous })
}

// SetStatusOut sends the status reports to out for the test.
func SetStatusOut(t *testing.T, out io.Writer) {
	t.Helper()

	previous := statusOut
	statusOut = func() io.Writer { return out }

	t.Cleanup(func() { statusOut = previous })
}

// SetBusyWait replaces how long a run waits for a busy clone for the test.
func SetBusyWait(t *testing.T, wait time.Duration) {
	t.Helper()

	previous := busyWait
	busyWait = wait

	t.Cleanup(func() { busyWait = previous })
}

// StartSharedAgent starts the agent container handoff agent keeps and returns
// the environment pointing at it with what ends it.
func StartSharedAgent(ctx context.Context) ([]string, func(), error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, nil, fmt.Errorf("loading config: %w", err)
	}

	agent, err := startSharedAgent(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	return agent.Env(), agent.Close, nil
}
