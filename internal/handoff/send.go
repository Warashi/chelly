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
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Send delivers the owner's refs to refs/remotes/upstream/<branch> in the
// clone without touching the agent's HEAD, index, or work tree, so that the
// agent can rebase onto them. refs defaults to the recorded branch.
//
// What was sent becomes a trusted start of the fetch check, so only branches
// and remote-tracking branches are accepted, never uncollected handoff refs.
func (h *Handoffs) Send(ctx context.Context, name string, refs []string) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	if _, err := h.probeExisting(ctx, rec); err != nil {
		return err
	}

	if len(refs) == 0 {
		refs = []string{headRef}
		if rec.branch != "" {
			refs = []string{"refs/heads/" + rec.branch}
		}
	}

	pairs, bundled, err := sendPairs(ctx, owner, rec, refs)
	if err != nil {
		return err
	}

	if len(bundled) == 0 {
		err = h.runScript(ctx, "send", rec.workspace, pairs, nil, io.Discard)
	} else {
		err = withBundle(ctx, owner, append([]string{"^" + rec.base}, bundled...), func(bundle io.Reader) error {
			return h.runScript(ctx, "send", rec.workspace, pairs, bundle, io.Discard)
		})
	}

	if err != nil {
		return err
	}

	return h.recordSent(ctx, owner, rec, pairs)
}

// sendPairs returns the (name, commit) pairs to place under upstream/ and the
// refs whose commits the clone may lack.
func sendPairs(ctx context.Context, owner repo, rec record, refs []string) ([]string, []string, error) {
	var pairs, bundled []string

	for _, ref := range refs {
		commit, err := owner.output(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %s does not exist here", ErrHandoff, ref)
		}

		full, err := owner.output(ctx, "rev-parse", "--symbolic-full-name", ref)
		if err != nil {
			return nil, nil, err
		}

		short, err := upstreamName(rec, ref, full)
		if err != nil {
			return nil, nil, err
		}

		pairs = append(pairs, short, commit)

		if !owner.succeeds(ctx, "merge-base", "--is-ancestor", commit, rec.base) {
			bundled = append(bundled, full)
		}
	}

	return pairs, bundled, nil
}

func upstreamName(rec record, ref, full string) (string, error) {
	switch {
	case strings.HasPrefix(full, "refs/remotes/"+remotePrefix):
		return "", fmt.Errorf("%w: %s is uncollected agent work, not an owner commit", ErrHandoff, ref)
	case full == headRef:
		return rec.agentBranch(), nil
	case strings.HasPrefix(full, "refs/heads/") && len(full) > len("refs/heads/"):
		return strings.TrimPrefix(full, "refs/heads/"), nil
	case strings.HasPrefix(full, "refs/remotes/") && strings.Count(full, "/") >= 3:
		return strings.TrimPrefix(full, "refs/remotes/"), nil
	default:
		return "", fmt.Errorf("%w: %s is not a branch or remote-tracking branch", ErrHandoff, ref)
	}
}

func (h *Handoffs) recordSent(ctx context.Context, owner repo, rec record, pairs []string) error {
	out, _ := owner.output(ctx, "config", "--get-all", rec.key("chelly-sent"))
	sent := strings.Split(out, "\n")

	for index := 0; index < len(pairs); index += 2 {
		name, commit := pairs[index], pairs[index+1]

		if !slices.Contains(sent, commit) {
			if err := owner.run(ctx, nil, io.Discard, "config", "--add", rec.key("chelly-sent"), commit); err != nil {
				return err
			}

			sent = append(sent, commit)
		}

		short, _ := owner.output(ctx, "rev-parse", "--short", commit)
		_, _ = fmt.Fprintf(h.Out, "sent %s as upstream/%s\n", short, name)
	}

	return nil
}
