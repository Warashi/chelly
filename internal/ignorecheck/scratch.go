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
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const checkIgnoreFields = 4

// scratch is an empty repository holding only the trusted rules, so that
// check-ignore evaluates candidate paths against them and nothing else.
type scratch struct {
	repo    repo
	sources map[string]string
	rules   policyRules
}

func installPolicy(ctx context.Context, root string, rules policyRules) (scratch, error) {
	dir := filepath.Join(root, "policy")
	template := filepath.Join(root, "empty-template")

	for _, path := range []string{dir, template} {
		if err := os.Mkdir(path, dirPerm); err != nil {
			return scratch{}, fmt.Errorf("%w: %w", ErrIntake, err)
		}
	}

	target := repo{path: dir, gitDir: false}
	if _, err := target.run(ctx, gitCall("init", "--quiet", "--template="+template)); err != nil {
		return scratch{}, err
	}

	ignoreCase := boolFalse
	if rules.ignoreCase {
		ignoreCase = boolTrue
	}

	if _, err := target.run(ctx, gitCall(gitConfig, "core.ignoreCase", ignoreCase)); err != nil {
		return scratch{}, err
	}

	sources, err := writeRules(ctx, target, rules)
	if err != nil {
		return scratch{}, err
	}

	return scratch{repo: target, sources: sources, rules: rules}, nil
}

// writeRules writes every rule source into the scratch repository and maps
// the paths check-ignore may report back to the label of their origin.
func writeRules(ctx context.Context, target repo, rules policyRules) (map[string]string, error) {
	dir := target.path
	sources := map[string]string{}

	for _, ignore := range rules.ignores {
		destination := filepath.Join(dir, filepath.FromSlash(ignore.path))
		if err := writeFile(destination, ignore.data); err != nil {
			return nil, err
		}

		label := "base:" + ignore.path
		sources[filepath.Clean(destination)] = label
		sources[filepath.Clean(ignore.path)] = label
	}

	globalSnapshot := filepath.Join(dir, ".git", "info", "global-exclude")
	if err := writeFile(globalSnapshot, rules.globalData); err != nil {
		return nil, err
	}

	if _, err := target.run(ctx, gitCall(gitConfig, "core.excludesFile", globalSnapshot)); err != nil {
		return nil, err
	}

	sources[filepath.Clean(globalSnapshot)] = labelGlobal

	if rules.hasInfo {
		infoSnapshot := filepath.Join(dir, ".git", "info", "exclude")
		if err := writeFile(infoSnapshot, rules.infoData); err != nil {
			return nil, err
		}

		sources[filepath.Clean(infoSnapshot)] = labelInfo
		sources[filepath.Clean(".git/info/exclude")] = labelInfo
	}

	return sources, nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return fmt.Errorf("%w: %w", ErrIntake, err)
	}

	if err := os.WriteFile(path, data, filePerm); err != nil {
		return fmt.Errorf("%w: %w", ErrIntake, err)
	}

	return nil
}

// inspect checks paths added by commit. A path that is a directory in the
// scratch tree (for example a file named like a directory holding a
// .gitignore) is checked alone with that directory moved aside, because
// check-ignore would otherwise judge it as a directory.
func (s scratch) inspect(ctx context.Context, commit string, paths []string) ([]Finding, error) {
	var ordinary, collisions []string

	for _, path := range paths {
		if info, err := os.Stat(filepath.Join(s.repo.path, filepath.FromSlash(path))); err == nil && info.IsDir() {
			collisions = append(collisions, path)
		} else {
			ordinary = append(ordinary, path)
		}
	}

	findings, err := s.inspectBatch(ctx, commit, ordinary)
	if err != nil {
		return nil, err
	}

	backup := filepath.Join(s.repo.path, ".git", "policy-path-type-backup")

	for _, path := range collisions {
		found, err := s.inspectMovedAside(ctx, commit, path, backup)
		if err != nil {
			return nil, err
		}

		findings = append(findings, found...)
	}

	return findings, nil
}

func (s scratch) inspectMovedAside(ctx context.Context, commit, path, backup string) ([]Finding, error) {
	if _, err := os.Lstat(backup); err == nil {
		return nil, fmt.Errorf("%w: internal scratch policy backup already exists", ErrIntake)
	}

	directory := filepath.Join(s.repo.path, filepath.FromSlash(path))
	if err := os.Rename(directory, backup); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIntake, err)
	}

	findings, checkErr := s.inspectBatch(ctx, commit, []string{path})

	if err := os.Rename(backup, directory); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrIntake, err)
	}

	return findings, checkErr
}

func (s scratch) inspectBatch(ctx context.Context, commit string, paths []string) ([]Finding, error) {
	if len(paths) == 0 {
		return nil, nil
	}

	submitted := map[string]string{}

	var input bytes.Buffer

	for _, path := range paths {
		key := "./" + path
		submitted[key] = path

		input.WriteString(key)
		input.WriteByte(0)
	}

	out, code, err := s.repo.runCode(ctx, call{
		args:          []string{"check-ignore", "--no-index", "--verbose", "--stdin", "-z"},
		ownerConfig:   false,
		globPathspecs: true,
		stdin:         input.Bytes(),
		okCodes:       []int{1},
	})
	if err != nil {
		return nil, err
	}

	if code == 1 {
		if len(out) != 0 {
			return nil, fmt.Errorf("%w: git check-ignore returned inconsistent output", ErrIntake)
		}

		return nil, nil
	}

	return s.parseCheckIgnore(commit, out, submitted)
}

func (s scratch) parseCheckIgnore(commit string, out []byte, submitted map[string]string) ([]Finding, error) {
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields)%checkIgnoreFields != 0 {
		return nil, fmt.Errorf("%w: malformed check-ignore output", ErrIntake)
	}

	var findings []Finding

	for index := 0; index < len(fields); index += checkIgnoreFields {
		source, line, pattern, path := fields[index], fields[index+1], fields[index+2], fields[index+3]

		original, ok := submitted[path]
		if !ok {
			return nil, fmt.Errorf("%w: check-ignore returned an unexpected path: %+q", ErrIntake, path)
		}

		if strings.HasPrefix(pattern, "!") {
			continue
		}

		label, err := s.sourceLabel(source)
		if err != nil {
			return nil, err
		}

		findings = append(findings, Finding{
			Commit: commit, Path: original, Source: label, Line: line, Pattern: pattern,
		})
	}

	return findings, nil
}

func (s scratch) sourceLabel(source string) (string, error) {
	normalized := filepath.Clean(source)

	mapped, ok := s.sources[normalized]
	if !ok && !filepath.IsAbs(normalized) {
		mapped, ok = s.sources[filepath.Join(s.repo.path, normalized)]
	}

	if !ok {
		return "", fmt.Errorf("%w: unexpected ignore rule origin: %+q", ErrIntake, source)
	}

	switch mapped {
	case labelGlobal:
		return s.rules.globalPath, nil
	case labelInfo:
		return s.rules.infoPath, nil
	default:
		return mapped, nil
	}
}

// additions returns the paths commit adds relative to previous. Type changes
// are accepted, gitlinks and unknown modes are rejected.
func additions(ctx context.Context, objects repo, previous, commit string) ([]string, error) {
	out, err := objects.run(ctx, gitCall(
		"diff-tree", "-r", "--raw", "--no-commit-id", "--no-renames", "--no-ext-diff",
		"--diff-filter=AT", "-z", previous, commit, "--",
	))
	if err != nil {
		return nil, err
	}

	fields := strings.Split(string(out), "\x00")
	if fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}

	if len(fields)%2 != 0 {
		return nil, fmt.Errorf("%w: malformed diff-tree status output for %s", ErrIntake, commit)
	}

	var paths []string

	for index := 0; index < len(fields); index += 2 {
		path, added, err := addition(commit, fields[index], fields[index+1])
		if err != nil {
			return nil, err
		}

		if added {
			paths = append(paths, path)
		}
	}

	return paths, nil
}

func addition(commit, metadata, path string) (string, bool, error) {
	parts := strings.Split(metadata, " ")

	const rawFields = 5
	if len(parts) != rawFields || !strings.HasPrefix(parts[0], ":") || (parts[4] != "A" && parts[4] != "T") {
		return "", false, fmt.Errorf("%w: malformed diff-tree status output for %s", ErrIntake, commit)
	}

	switch newMode := parts[1]; newMode {
	case "160000":
		return "", false, fmt.Errorf("%w: unsupported gitlink addition in %s: %+q", ErrIntake, commit, path)
	case "100644", "100755", "120000":
	default:
		return "", false, fmt.Errorf("%w: unsupported added path mode %s in %s: %+q",
			ErrIntake, newMode, commit, path)
	}

	if !safeTreePath([]byte(path)) {
		return "", false, fmt.Errorf("%w: unsafe candidate tree path in %s: %+q", ErrIntake, commit, path)
	}

	return path, parts[4] == "A", nil
}
