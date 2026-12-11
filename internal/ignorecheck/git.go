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

package ignorecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// repo is a Git repository addressed either as a working tree (git -C) or,
// for the object repository, directly as a Git directory (git --git-dir).
type repo struct {
	path   string
	gitDir bool
}

func gitCall(args ...string) call {
	return call{args: args, ownerConfig: false, globPathspecs: false, stdin: nil, okCodes: nil}
}

// ownerConfigCall reads the owner's own Git configuration; exit code 1 means
// the key is unset.
func ownerConfigCall(args ...string) call {
	return call{
		args: append([]string{gitConfig}, args...), ownerConfig: true, globPathspecs: false, stdin: nil, okCodes: []int{1},
	}
}

const (
	gitConfig   = "config"
	gitRevParse = "rev-parse"
)

type call struct {
	args []string
	// ownerConfig keeps the owner's global and system Git configuration, which
	// is needed only to read the owner's ignore settings.
	ownerConfig bool
	// globPathspecs lets check-ignore treat its input as patterns; every
	// other call takes paths literally.
	globPathspecs bool
	stdin         []byte
	okCodes       []int
}

// run runs Git with replace objects, hooks, and fsmonitor disabled, and
// returns stdout. An exit code listed in okCodes besides 0 is reported through
// runCode instead of an error.
func (r repo) run(ctx context.Context, opts call) ([]byte, error) {
	out, _, err := r.runCode(ctx, opts)

	return out, err
}

func (r repo) runCode(ctx context.Context, opts call) ([]byte, int, error) {
	args := []string{"--no-replace-objects"}
	if !opts.globPathspecs {
		args = append(args, "--literal-pathspecs")
	}

	if r.gitDir {
		args = append(args, "--git-dir="+r.path)
	} else {
		args = append(args, "-C", r.path)
	}

	args = append(args, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null")
	args = append(args, opts.args...)

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = safeEnv(opts.ownerConfig)

	if opts.stdin != nil {
		cmd.Stdin = bytes.NewReader(opts.stdin)
	}

	var stdout, stderr bytes.Buffer

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.Bytes(), 0, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && slices.Contains(opts.okCodes, exitErr.ExitCode()) {
		return stdout.Bytes(), exitErr.ExitCode(), nil
	}

	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = err.Error()
	}

	return nil, 0, fmt.Errorf("%w: git %s: %s", ErrIntake, strings.Join(opts.args, " "), detail)
}

var repoEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_NAMESPACE",
}

var configEnv = []string{
	"GIT_CONFIG", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM",
	"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_SYSTEM", "GIT_GLOB_PATHSPECS",
	"GIT_ICASE_PATHSPECS", "GIT_LITERAL_PATHSPECS", "GIT_NOGLOB_PATHSPECS",
}

func safeEnv(ownerConfig bool) []string {
	env := make([]string, 0, len(os.Environ()))

	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(repoEnv, name) {
			continue
		}

		if !ownerConfig && (slices.Contains(configEnv, name) ||
			strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_")) {
			continue
		}

		env = append(env, entry)
	}

	env = append(env, "GIT_NO_REPLACE_OBJECTS=1", "GIT_TERMINAL_PROMPT=0")
	if !ownerConfig {
		env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
			"GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_ATTR_NOSYSTEM=1")
	}

	return env
}
