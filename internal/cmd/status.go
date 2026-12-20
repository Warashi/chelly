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
	"io"
	"os"

	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/progstatus"
	"github.com/spf13/cobra"
)

// statusOut returns where the status reports go; tests swap it. It is stderr
// when that is a terminal, because stdout carries what a command prints for
// its caller, and nowhere otherwise.
var statusOut = func() io.Writer {
	if container.IsTTY(os.Stderr) {
		return os.Stderr
	}

	return io.Discard
}

func newStatus() progstatus.Reporter {
	return progstatus.New(statusOut(), "chelly")
}

// withStatus reports the command as working while operation runs, and then
// as done or with the error that ended it.
func withStatus(cobraCmd *cobra.Command, operation func(progstatus.Reporter) error) error {
	status := newStatus()
	name := cobraCmd.CommandPath()

	status.Working(name)

	if err := operation(status); err != nil {
		status.Error(name + ": " + err.Error())

		return err
	}

	status.Done(name)

	return nil
}
