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

func TestClonesLabelArgs_LabelsTheClonesAsAJSONArray(t *testing.T) {
	t.Parallel()

	got := container.ClonesLabelArgs([]string{"/r/a,b/x", "/r/c/y"})
	want := []string{"--label", container.ClonesLabel + `=["/r/a,b/x","/r/c/y"]`}

	if !slices.Equal(got, want) {
		t.Errorf("ClonesLabelArgs = %q, want %q", got, want)
	}

	if got := container.ClonesLabelArgs(nil); got != nil {
		t.Errorf("ClonesLabelArgs(nil) = %q, want nothing", got)
	}
}

//nolint:paralleltest // a fork in a parallel test can hold the script open for writing (ETXTBSY)
func TestClonesInUse_ReadsTheLabelsOfLabeledContainers(t *testing.T) {
	runtime := fakeRuntime(t, `case "$1" in
ps) [ "$4" = "label=`+container.ClonesLabel+`" ] || exit 1; printf 'abc\ndef\n' ;;
inspect) [ "$4 $5" = "abc def" ] || exit 1; printf '["/r/a,b/x"]\n\n["/r/c/y","/r/d/z"]\n' ;;
esac`)

	got, err := container.ClonesInUse(t.Context(), runtime)
	if err != nil {
		t.Fatalf("ClonesInUse: %v", err)
	}

	if want := []string{"/r/a,b/x", "/r/c/y", "/r/d/z"}; !slices.Equal(got, want) {
		t.Errorf("ClonesInUse = %q, want %q", got, want)
	}
}

//nolint:paralleltest // a fork in a parallel test can hold the script open for writing (ETXTBSY)
func TestClonesInUse_KeepsTheClonesOfContainersThatStillExist(t *testing.T) {
	runtime := fakeRuntime(t, `case "$1" in
ps) printf 'abc\ngone\n' ;;
inspect) printf '["/a"]\n'; echo 'no such object: gone' >&2; exit 125 ;;
esac`)

	got, err := container.ClonesInUse(t.Context(), runtime)
	if err != nil || !slices.Equal(got, []string{"/a"}) {
		t.Errorf("ClonesInUse = %q, %v, want /a", got, err)
	}
}

//nolint:paralleltest // a fork in a parallel test can hold the script open for writing (ETXTBSY)
func TestClonesInUse_WithoutContainersDoesNotInspect(t *testing.T) {
	runtime := fakeRuntime(t, `[ "$1" = ps ] || exit 1`)

	if got, err := container.ClonesInUse(t.Context(), runtime); err != nil || got != nil {
		t.Errorf("ClonesInUse = %q, %v, want nothing", got, err)
	}
}

//nolint:paralleltest // a fork in a parallel test can hold the script open for writing (ETXTBSY)
func TestClonesInUse_FailsWhenTheRuntimeFails(t *testing.T) {
	if _, err := container.ClonesInUse(t.Context(), fakeRuntime(t, "exit 125")); err == nil {
		t.Error("ClonesInUse returned nil")
	}
}
