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

package session

import (
	"path/filepath"

	"github.com/Warashi/chelly/internal/handoff"
)

// Name returns the session name of a run in dir that did not collect a
// handoff: "<repo> / <handoff name>" inside a clone below the root, else the
// name of the Git working tree around dir, else the name of dir.
func (w Root) Name(dir string) string {
	dir = resolve(dir)

	if clone := w.cloneOf(dir); clone != "" {
		name, err := handoff.Name(filepath.Base(clone))
		if err == nil {
			return filepath.Base(filepath.Dir(clone)) + " / " + name
		}
	}

	for top := dir; ; top = filepath.Dir(top) {
		if exists(filepath.Join(top, ".git")) {
			return filepath.Base(top)
		}

		if top == filepath.Dir(top) {
			return filepath.Base(dir)
		}
	}
}
