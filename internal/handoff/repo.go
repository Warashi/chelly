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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// ErrGit is returned when a Git command in the owner's repository fails.
var ErrGit = errors.New("git failed")

// repo is the owner's repository, addressed through the directory the
// command runs in so that a linked worktree keeps its own HEAD.
type repo struct {
	dir      string
	toplevel string
	gitDir   string
}

func openRepo(ctx context.Context, dir string) (repo, error) {
	probe := repo{dir: dir, toplevel: "", gitDir: ""}

	toplevel, err := probe.output(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return repo{}, fmt.Errorf("%w: run inside the owner's repository", ErrHandoff)
	}

	gitDir, err := probe.output(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return repo{}, err
	}

	return repo{dir: dir, toplevel: toplevel, gitDir: gitDir}, nil
}

// output runs git and returns stdout without the trailing newline.
func (r repo) output(ctx context.Context, args ...string) (string, error) {
	var stdout bytes.Buffer
	if err := r.run(ctx, nil, &stdout, args...); err != nil {
		return "", err
	}

	return strings.TrimSuffix(stdout.String(), "\n"), nil
}

// succeeds reports whether git exits with 0, for predicates such as
// cat-file -e and merge-base --is-ancestor.
func (r repo) succeeds(ctx context.Context, args ...string) bool {
	return r.run(ctx, nil, io.Discard, args...) == nil
}

func (r repo) run(ctx context.Context, stdin io.Reader, stdout io.Writer, args ...string) error {
	//nolint:gosec // git with arguments chosen by this package
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.dir}, args...)...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())

		var exitErr *exec.ExitError
		if detail == "" || !errors.As(err, &exitErr) {
			detail = err.Error()
		}

		return fmt.Errorf("%w: git %s: %s", ErrGit, strings.Join(args, " "), detail)
	}

	return nil
}

// in returns the repository at a path relative to the toplevel, for submodules.
func (r repo) in(path string) repo {
	return repo{dir: r.toplevel + "/" + path, toplevel: r.toplevel + "/" + path, gitDir: ""}
}
