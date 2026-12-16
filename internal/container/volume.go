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

package container

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

var (
	// ErrNoVolumeSubpath is returned for a runtime chelly cannot mount part of a volume with.
	ErrNoVolumeSubpath = errors.New("runtime cannot mount a subpath of a volume")

	// ErrMountField is returned for a volume mount field the --mount syntax cannot carry.
	ErrMountField = errors.New("volume mount field cannot hold a comma, quote, or newline")
)

// VolumeMount mounts the directory Subpath of the named Volume, or all of it
// when Subpath is empty, at Target.
type VolumeMount struct {
	Volume  string
	Subpath string
	Target  string
}

// subpathOptions names the --mount option for the subpath of a volume, keyed
// by the basename of the container command. Apple container is left out: it
// cannot mount a writable named volume in several containers at once.
var subpathOptions = map[string]string{
	runtimePodman: "subpath",
	runtimeDocker: "volume-subpath",
}

// VolumeMountArgs returns the --mount arguments of mounts for containerCmd.
func VolumeMountArgs(containerCmd string, mounts []VolumeMount) ([]string, error) {
	option, ok := subpathOptions[filepath.Base(containerCmd)]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoVolumeSubpath, containerCmd)
	}

	args := make([]string, 0, len(mounts))

	for _, mount := range mounts {
		for _, field := range []string{mount.Volume, mount.Subpath, mount.Target} {
			if strings.ContainsAny(field, ",\"'\n") {
				return nil, fmt.Errorf("%w: %q", ErrMountField, field)
			}
		}

		spec := "type=volume,src=" + mount.Volume + ",dst=" + mount.Target
		if mount.Subpath != "" {
			spec += "," + option + "=" + mount.Subpath
		}

		args = append(args, "--mount", spec)
	}

	return args, nil
}
