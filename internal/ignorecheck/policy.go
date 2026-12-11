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
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	gitignoreFile = ".gitignore"
	labelGlobal   = "GLOBAL"
	labelInfo     = "INFO"
	filePerm      = 0o600
	dirPerm       = 0o700
	boolTrue      = "true"
	boolFalse     = "false"
	treeFields    = 3 // mode, type, object
)

type ignoreFile struct {
	path string
	data []byte
}

// policyRules is a snapshot of every ignore rule source the owner trusts.
type policyRules struct {
	ignores    []ignoreFile
	globalPath string
	globalData []byte
	infoPath   string
	infoData   []byte
	hasInfo    bool
	ignoreCase bool
}

func loadPolicy(ctx context.Context, policy repo, base string) (policyRules, error) {
	ignores, err := baseIgnores(ctx, policy, base)
	if err != nil {
		return policyRules{}, err
	}

	globalPath, globalData, err := globalExcludes(ctx, policy)
	if err != nil {
		return policyRules{}, err
	}

	infoPath, infoData, hasInfo, err := infoExcludes(ctx, policy)
	if err != nil {
		return policyRules{}, err
	}

	ignoreCase, err := policyIgnoreCase(ctx, policy)
	if err != nil {
		return policyRules{}, err
	}

	return policyRules{
		ignores:    ignores,
		globalPath: globalPath,
		globalData: globalData,
		infoPath:   infoPath,
		infoData:   infoData,
		hasInfo:    hasInfo,
		ignoreCase: ignoreCase,
	}, nil
}

func baseIgnores(ctx context.Context, policy repo, base string) ([]ignoreFile, error) {
	out, err := policy.run(ctx, gitCall("ls-tree", "-rz", "--full-tree", base))
	if err != nil {
		return nil, err
	}

	var ignores []ignoreFile

	for record := range bytes.SplitSeq(out, []byte{0}) {
		if len(record) == 0 {
			continue
		}

		object, path, err := ignoreBlob(record)
		if err != nil {
			return nil, err
		}

		if object == "" {
			continue
		}

		data, err := policy.run(ctx, gitCall("cat-file", "blob", object))
		if err != nil {
			return nil, err
		}

		ignores = append(ignores, ignoreFile{path: path, data: data})
	}

	return ignores, nil
}

// ignoreBlob parses one ls-tree record and returns the object of a regular
// .gitignore file, or "" for any other entry. Symlinked .gitignore files are
// skipped so that the policy never follows a link.
func ignoreBlob(record []byte) (string, string, error) {
	metadata, path, ok := bytes.Cut(record, []byte("\t"))

	fields := strings.SplitN(string(metadata), " ", treeFields)
	if !ok || len(fields) != treeFields {
		return "", "", fmt.Errorf("%w: malformed ls-tree output", ErrIntake)
	}

	if !safeTreePath(path) {
		return "", "", fmt.Errorf("%w: unsafe path in trusted BASE tree: %s", ErrIntake, quote(path))
	}

	if filepath.Base(string(path)) != gitignoreFile || fields[1] != "blob" ||
		(fields[0] != "100644" && fields[0] != "100755") {
		return "", "", nil
	}

	return fields[2], string(path), nil
}

func globalExcludes(ctx context.Context, policy repo) (string, []byte, error) {
	out, code, err := policy.runCode(ctx, ownerConfigCall("--null", "--path", "--get", "core.excludesFile"))
	if err != nil {
		return "", nil, err
	}

	if code == 0 {
		raw, ok := bytes.CutSuffix(out, []byte{0})
		if !ok {
			return "", nil, fmt.Errorf("%w: malformed core.excludesFile config output", ErrIntake)
		}

		if len(raw) == 0 {
			return "", nil, fmt.Errorf("%w: configured core.excludesFile is empty", ErrIntake)
		}

		path := string(raw)
		if !filepath.IsAbs(path) {
			path = filepath.Join(policy.path, path)
		}

		data, _, err := readOptional(path, "global exclude file", true)

		return path, data, err
	}

	path, err := defaultGlobalExcludes()
	if err != nil {
		return "", nil, err
	}

	data, _, err := readOptional(path, "global exclude file", false)

	return path, data, err
}

func defaultGlobalExcludes() (string, error) {
	if configHome := os.Getenv("XDG_CONFIG_HOME"); configHome != "" {
		return filepath.Join(configHome, "git", "ignore"), nil
	}

	home := os.Getenv("HOME")
	if home == "" {
		return "", fmt.Errorf("%w: HOME is unset while resolving the default global exclude file", ErrIntake)
	}

	return filepath.Join(home, ".config", "git", "ignore"), nil
}

func infoExcludes(ctx context.Context, policy repo) (string, []byte, bool, error) {
	out, err := policy.run(ctx, gitCall(gitRevParse, "--path-format=absolute", "--git-path", "info/exclude"))
	if err != nil {
		return "", nil, false, err
	}

	raw, ok := bytes.CutSuffix(out, []byte("\n"))
	if !ok || len(raw) == 0 {
		return "", nil, false, fmt.Errorf("%w: malformed info exclude path output", ErrIntake)
	}

	path := string(raw)
	data, found, err := readOptional(path, "info exclude file", false)

	return path, data, found, err
}

func policyIgnoreCase(ctx context.Context, policy repo) (bool, error) {
	out, code, err := policy.runCode(ctx, ownerConfigCall("--type=bool", "--get", "core.ignoreCase"))
	if err != nil {
		return false, err
	}

	if code == 1 {
		return false, nil
	}

	switch string(bytes.TrimSpace(out)) {
	case boolTrue:
		return true, nil
	case boolFalse:
		return false, nil
	default:
		return false, fmt.Errorf("%w: malformed core.ignoreCase config output", ErrIntake)
	}
}

func readOptional(path, label string, required bool) ([]byte, bool, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the owner's own ignore files
	if err == nil {
		return data, true, nil
	}

	if errors.Is(err, fs.ErrNotExist) && !required {
		return nil, false, nil
	}

	return nil, false, fmt.Errorf("%w: cannot read %s %s: %w", ErrIntake, label, path, err)
}

func safeTreePath(path []byte) bool {
	if len(path) == 0 || path[0] == '/' {
		return false
	}

	for part := range bytes.SplitSeq(path, []byte("/")) {
		switch string(part) {
		case "", ".", "..", ".git":
			return false
		}
	}

	return true
}

func quote(value []byte) string {
	return fmt.Sprintf("%+q", value)
}
