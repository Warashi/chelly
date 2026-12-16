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
	"os"
	"path/filepath"
)

// Name returns the session name of a run in dir that mounts it: the name of
// the Git working tree around dir, else the name of dir.
func Name(dir string) string {
	if physical, err := filepath.EvalSymlinks(dir); err == nil {
		dir = physical
	}

	for top := dir; ; top = filepath.Dir(top) {
		if _, err := os.Stat(filepath.Join(top, ".git")); err == nil {
			return filepath.Base(top)
		}

		if top == filepath.Dir(top) {
			return filepath.Base(dir)
		}
	}
}
