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
	"fmt"

	"github.com/Warashi/chelly/internal/handoff"
	"github.com/spf13/cobra"
)

func newHandoffCommand() *cobra.Command {
	handoffCmd := &cobra.Command{
		Use:   "handoff",
		Short: "Move Git history between your repository and isolated agent clones",
	}

	handoffCmd.AddCommand(newHandoffIDCommand())
	handoffCmd.AddCommand(newHandoffNameCommand())

	return handoffCmd
}

func newHandoffIDCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "id NAME",
		Short:        "Print the ID of a handoff name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			id, err := handoff.ID(args[0])
			if err != nil {
				return fmt.Errorf("resolving id: %w", err)
			}

			cobraCmd.Println(id)

			return nil
		},
	}
}

func newHandoffNameCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "name ID",
		Short:        "Print the handoff name of an ID",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			name, err := handoff.Name(args[0])
			if err != nil {
				return fmt.Errorf("resolving name: %w", err)
			}

			cobraCmd.Println(name)

			return nil
		},
	}
}
