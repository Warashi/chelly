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
	"path/filepath"
)

// Where prints the directory holding the clones of the owner's repository.
func (h *Handoffs) Where(ctx context.Context) error {
	owner, err := openRepo(ctx, h.Dir)
	if err != nil {
		return err
	}

	proj, err := project(ctx, owner)
	if err != nil {
		return err
	}

	return h.printf("%s\n", filepath.Join(h.Root, proj))
}
