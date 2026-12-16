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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type submodule struct {
	path   string
	commit string
}

// submoduleRefs name the commits of the submodule bundle by their position
// in the arguments of the submodules script.
const submoduleRefs = "refs/chelly-handoff/submodule/"

// collectSubmodules lists the gitlinks of commit that can be sent, before the
// clone is changed: uninitialized ones are skipped with a warning, and a
// missing commit stops the operation.
func (h *Handoffs) collectSubmodules(ctx context.Context, owner repo, commit string) ([]submodule, error) {
	out, err := owner.output(ctx, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}

	var subs []submodule

	for entry := range bytes.SplitSeq([]byte(out), []byte{0}) {
		meta, path, ok := bytes.Cut(entry, []byte("\t"))
		if !ok || !bytes.HasPrefix(meta, []byte("160000 commit ")) {
			continue
		}

		sub := submodule{path: string(path), commit: string(meta[len("160000 commit "):])}

		if _, err := os.Stat(filepath.Join(owner.toplevel, sub.path, ".git")); err != nil {
			_, _ = fmt.Fprintf(h.Err, "chelly handoff: submodule %s is not initialized here; not sent\n", sub.path)

			continue
		}

		if !owner.in(sub.path).succeeds(ctx, "cat-file", "-e", sub.commit+"^{commit}") {
			return nil, fmt.Errorf("%w: submodule %s does not have %s; run git submodule update first",
				ErrHandoff, sub.path, sub.commit)
		}

		subs = append(subs, sub)
	}

	return subs, nil
}

// sendSubmodules sends the commits of subs in one bundle and one agent run.
// The bundle comes from a temporary repository that borrows the objects of
// every submodule, because a bundle holds the objects of one repository.
func (h *Handoffs) sendSubmodules(ctx context.Context, owner repo, rec record, subs []submodule) error {
	if len(subs) == 0 {
		return nil
	}

	dir, err := os.MkdirTemp("", "chelly-handoff-submodules-*")
	if err != nil {
		return fmt.Errorf("creating submodule repository: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	staging := repo{dir: dir, toplevel: "", gitDir: ""}
	if err := staging.run(ctx, nil, io.Discard, "init", "--quiet", "--bare", "--template="); err != nil {
		return err
	}

	var alternates, refs strings.Builder

	args := make([]string, 0, 2*len(subs)) //nolint:mnd // a path and a commit for each

	for index, sub := range subs {
		objects, err := owner.in(sub.path).output(ctx, "rev-parse", "--path-format=absolute", "--git-path", "objects")
		if err != nil {
			return err
		}

		_, _ = fmt.Fprintf(&alternates, "%s\n", objects)
		_, _ = fmt.Fprintf(&refs, "create %s%d %s\n", submoduleRefs, index, sub.commit)

		args = append(args, sub.path, sub.commit)
	}

	alternatesFile := filepath.Join(dir, "objects", "info", "alternates")
	if err := os.WriteFile(alternatesFile, []byte(alternates.String()), filePerm); err != nil {
		return fmt.Errorf("writing alternates: %w", err)
	}

	if err := staging.run(ctx, strings.NewReader(refs.String()), io.Discard, "update-ref", "--stdin"); err != nil {
		return err
	}

	err = withBundle(ctx, staging, []string{"--all"}, func(bundle io.Reader) error {
		return h.runScript(ctx, "submodules", rec.clone, args, bundle, io.Discard)
	})
	if err != nil {
		return fmt.Errorf("%w: cannot send submodules to %s: %w", ErrHandoff, rec.clone, err)
	}

	return nil
}
