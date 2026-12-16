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
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

type submodule struct {
	path   string
	commit string
}

const (
	transferRef = "refs/chelly-handoff/transfer"
	// submoduleArgs are the path, the commit, and the bundle size.
	submoduleArgs = 3
)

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

// sendSubmodules sends the commits of subs in one agent run: a bundle of
// each, created in parallel, is concatenated on stdin, and the agent splits
// the stream by the sizes in its arguments.
func (h *Handoffs) sendSubmodules(ctx context.Context, owner repo, rec record, subs []submodule) error {
	if len(subs) == 0 {
		return nil
	}

	dir, err := os.MkdirTemp("", "chelly-handoff-submodules-*")
	if err != nil {
		return fmt.Errorf("creating bundle directory: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }()

	bundles, err := bundleSubmodules(ctx, owner, subs, dir)
	if err != nil {
		return err
	}

	args := make([]string, 0, submoduleArgs*len(subs))
	readers := make([]io.Reader, 0, len(subs))

	for index, sub := range subs {
		bundle, err := os.Open(bundles[index])
		if err != nil {
			return fmt.Errorf("opening bundle file: %w", err)
		}

		defer func() { _ = bundle.Close() }()

		info, err := bundle.Stat()
		if err != nil {
			return fmt.Errorf("reading bundle file: %w", err)
		}

		args = append(args, sub.path, sub.commit, strconv.FormatInt(info.Size(), 10))
		readers = append(readers, bundle)
	}

	if err := h.runScript(ctx, "submodules", rec.clone, args, io.MultiReader(readers...), io.Discard); err != nil {
		return fmt.Errorf("%w: cannot send submodules to %s: %w", ErrHandoff, rec.clone, err)
	}

	return nil
}

// bundleSubmodules writes a bundle of the commit of each submodule into dir,
// at most one per CPU at a time, through a temporary ref in the submodule,
// because a bundle needs a ref.
func bundleSubmodules(ctx context.Context, owner repo, subs []submodule, dir string) ([]string, error) {
	paths := make([]string, len(subs))
	errs := make([]error, len(subs))
	slots := make(chan struct{}, runtime.NumCPU())

	var group sync.WaitGroup

	for index, sub := range subs {
		paths[index] = filepath.Join(dir, strconv.Itoa(index)+".bundle")

		group.Go(func() {
			slots <- struct{}{}

			defer func() { <-slots }()

			subRepo := owner.in(sub.path)
			if errs[index] = subRepo.run(ctx, nil, io.Discard, "update-ref", transferRef, sub.commit); errs[index] != nil {
				return
			}

			defer func() { _ = subRepo.run(context.WithoutCancel(ctx), nil, io.Discard, "update-ref", "-d", transferRef) }()

			errs[index] = subRepo.run(ctx, nil, io.Discard, "bundle", "create", "--quiet", paths[index], transferRef)
		})
	}

	group.Wait()

	return paths, errors.Join(errs...)
}
