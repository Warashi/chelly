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
)

type submodule struct {
	path   string
	commit string
}

const transferRef = "refs/chelly-handoff/transfer"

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

// sendSubmodule sends one submodule commit through a temporary ref, because
// a bundle needs a ref, and checks it out detached in the clone.
func (h *Handoffs) sendSubmodule(ctx context.Context, owner repo, rec record, sub submodule) error {
	subRepo := owner.in(sub.path)
	if err := subRepo.run(ctx, nil, io.Discard, "update-ref", transferRef, sub.commit); err != nil {
		return err
	}

	defer func() { _ = subRepo.run(context.WithoutCancel(ctx), nil, io.Discard, "update-ref", "-d", transferRef) }()

	err := withBundle(ctx, subRepo, []string{transferRef}, func(bundle io.Reader) error {
		return h.runScript(ctx, "submodule", rec.workspace, []string{sub.path, sub.commit}, bundle, io.Discard)
	})
	if err != nil {
		return fmt.Errorf("%w: cannot send submodule %s to %s: %w", ErrHandoff, sub.path, rec.workspace, err)
	}

	return nil
}
