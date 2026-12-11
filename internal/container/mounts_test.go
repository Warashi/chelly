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
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Warashi/chelly/internal/container"
)

// fakeRuntime writes a runtime script that answers ps and inspect from body.
func fakeRuntime(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "podman")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec
		t.Fatal(err)
	}

	return path
}

func TestMountSources_ListsTheSourcesOfRunningContainers(t *testing.T) {
	t.Parallel()

	runtime := fakeRuntime(t, `case "$1" in
ps) printf 'abc\ndef\n' ;;
inspect) [ "$4 $5" = "abc def" ] || exit 1; printf '/a b\nvolume\n\n/c\n' ;;
esac`)

	got, err := container.MountSources(t.Context(), runtime)
	if err != nil {
		t.Fatalf("MountSources: %v", err)
	}

	if want := []string{"/a b", "volume", "/c"}; !slices.Equal(got, want) {
		t.Errorf("MountSources = %q, want %q", got, want)
	}
}

func TestMountSources_KeepsTheSourcesOfContainersThatStillExist(t *testing.T) {
	t.Parallel()

	runtime := fakeRuntime(t, `case "$1" in
ps) printf 'abc\ngone\n' ;;
inspect) printf '/a\n'; echo 'no such object: gone' >&2; exit 125 ;;
esac`)

	got, err := container.MountSources(t.Context(), runtime)
	if err != nil || !slices.Equal(got, []string{"/a"}) {
		t.Errorf("MountSources = %q, %v, want /a", got, err)
	}
}

func TestMountSources_WithoutContainersDoesNotInspect(t *testing.T) {
	t.Parallel()

	runtime := fakeRuntime(t, `[ "$1" = ps ] || exit 1`)

	if got, err := container.MountSources(t.Context(), runtime); err != nil || got != nil {
		t.Errorf("MountSources = %q, %v, want nothing", got, err)
	}
}

func TestMountSources_FailsWhenTheRuntimeFails(t *testing.T) {
	t.Parallel()

	if _, err := container.MountSources(t.Context(), fakeRuntime(t, "exit 125")); err == nil {
		t.Error("MountSources returned nil")
	}
}
