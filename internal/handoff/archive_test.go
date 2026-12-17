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

package handoff_test

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Warashi/chelly/internal/handoff"
)

const readme = "README"

func (e *env) commitPaths(dir string, files map[string]string) {
	e.t.Helper()

	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			e.t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			e.t.Fatal(err)
		}

		e.git(dir, "add", "-f", "--", name)
	}

	e.git(dir, "-c", "commit.gpgSign=false", "commit", "-q", "-m", "change")
}

func readTar(t *testing.T, data []byte) map[string]string {
	t.Helper()

	files := map[string]string{}
	reader := tar.NewReader(bytes.NewReader(data))

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return files
		}

		if err != nil {
			t.Fatalf("reading tar: %v", err)
		}

		if header.Typeflag != tar.TypeReg {
			t.Errorf("%s: type %c, want a regular file", header.Name, header.Typeflag)
		}

		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}

		files[header.Name] = string(content)
	}
}

func TestArchiveWritesTheCommittedFilesBelowThePaths(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	clone := testEnv.clone()
	testEnv.commitPaths(clone, map[string]string{
		"tasks/events/2026-W51.jsonl":  "{\"t\":\"a\"}\n",
		"tasks/events/new\nline.jsonl": "odd\n",
		"notes/other.org":              "other\n",
	})
	// The work tree is not what the agent committed.
	if err := os.WriteFile(filepath.Join(clone, "tasks/events/2026-W51.jsonl"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	testEnv.out.Reset()

	if err := testEnv.handoffs().Archive(context.Background(), testName, []string{"tasks/events/", readme}); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	want := map[string]string{
		readme:                         "base\n",
		"tasks/events/2026-W51.jsonl":  "{\"t\":\"a\"}\n",
		"tasks/events/new\nline.jsonl": "odd\n",
	}
	if got := readTar(t, testEnv.out.Bytes()); !maps.Equal(got, want) {
		t.Errorf("archive = %q, want %q", got, want)
	}
}

func TestArchiveDoesNotRunTheFiltersOfTheClone(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()
	clone := testEnv.clone()
	marker := filepath.Join(t.TempDir(), "ran")
	testEnv.git(clone, "config", "filter.agent.smudge", "touch "+marker+"; tr a-z A-Z")
	testEnv.git(clone, "config", "filter.agent.textconv", "touch "+marker+"; cat")
	testEnv.commitPaths(clone, map[string]string{
		".gitattributes": "* filter=agent export-subst\n",
		"f":              "raw $Format:%H$\n",
	})
	testEnv.out.Reset()

	if err := testEnv.handoffs().Archive(context.Background(), testName, nil); err != nil {
		t.Fatalf("Archive: %v", err)
	}

	files := readTar(t, testEnv.out.Bytes())
	if got := files["f"]; got != "raw $Format:%H$\n" {
		t.Errorf("f = %q, want the blob as committed", got)
	}

	if _, err := os.Stat(marker); err == nil {
		t.Error("a filter of the clone ran")
	}

	names := slices.Sorted(maps.Keys(files))
	if !slices.Equal(names, []string{".gitattributes", ".gitignore", readme, "f"}) {
		t.Errorf("files = %v", names)
	}
}

func TestArchiveFailsWithoutTheHandoff(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)

	err := testEnv.handoffs().Archive(context.Background(), testName, nil)
	if !errors.Is(err, handoff.ErrHandoff) {
		t.Fatalf("Archive error = %v, want ErrHandoff", err)
	}
}

func TestArchiveFailsWhenTheCloneIsMissing(t *testing.T) {
	t.Parallel()

	testEnv := newEnv(t)
	testEnv.createOnBranch()

	if err := os.RemoveAll(testEnv.clone()); err != nil {
		t.Fatal(err)
	}

	if err := testEnv.handoffs().Archive(context.Background(), testName, nil); err == nil {
		t.Fatal("Archive succeeded without a clone")
	}
}
