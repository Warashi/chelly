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

package container_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Warashi/chelly/internal/container"
)

const (
	testVolume = "handoff"
	flagMount  = "--mount"
)

func TestVolumeMountArgs_NamesTheSubpathTheWayTheRuntimeDoes(t *testing.T) {
	t.Parallel()

	mounts := []container.VolumeMount{
		{Volume: testVolume, Subpath: "", Target: "/handoff"},
		{Volume: testVolume, Subpath: "github.com/a/b/fix", Target: "/ghq/github.com/a/b"},
	}

	options := map[string]string{testContainerCmdPodman: "subpath", testContainerCmdDocker: "volume-subpath"}
	for runtime, option := range options {
		got, err := container.VolumeMountArgs(runtime, mounts)
		want := []string{
			flagMount, "type=volume,src=handoff,dst=/handoff",
			flagMount, "type=volume,src=handoff,dst=/ghq/github.com/a/b," + option + "=github.com/a/b/fix",
		}

		if err != nil || !slices.Equal(got, want) {
			t.Errorf("VolumeMountArgs(%s) = %q, %v, want %q", runtime, got, err, want)
		}
	}
}

func TestVolumeMountArgs_RefusesWhatItCannotMount(t *testing.T) {
	t.Parallel()

	mount := []container.VolumeMount{{Volume: testVolume, Subpath: "", Target: "/handoff"}}
	if _, err := container.VolumeMountArgs("container", mount); !errors.Is(err, container.ErrNoVolumeSubpath) {
		t.Errorf("VolumeMountArgs(container) = %v, want %v", err, container.ErrNoVolumeSubpath)
	}

	comma := []container.VolumeMount{{Volume: testVolume, Subpath: "a,b/c", Target: "/ghq/a,b"}}
	if _, err := container.VolumeMountArgs(testContainerCmdPodman, comma); !errors.Is(err, container.ErrMountField) {
		t.Errorf("VolumeMountArgs with a comma = %v, want %v", err, container.ErrMountField)
	}
}
