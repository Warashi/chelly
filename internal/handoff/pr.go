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
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
)

// pullRequest is what gh pr view reports about a pull request.
type pullRequest struct {
	HeadRefOid string `json:"headRefOid"`
	URL        string `json:"url"`
}

// FetchPullRequest fetches the head of pull request number into the owner's
// repository and returns its commit, for Create, and the default handoff
// name, <repository>-pr-<number>: the same number names pull requests of
// other repositories, which run --handoff would otherwise gather together. The head is fetched from
// refs/pull/<number>/head of the repository in the pull request's own URL,
// which holds it even for a fork, so no remote of the owner is relied on.
func (h *Handoffs) FetchPullRequest(ctx context.Context, ghProgram string, number int) (string, string, error) {
	owner, err := h.open(ctx)
	if err != nil {
		return "", "", err
	}

	request, err := viewPullRequest(ctx, owner.dir, ghProgram, number)
	if err != nil {
		return "", "", err
	}

	base, ok := strings.CutSuffix(request.URL, "/pull/"+strconv.Itoa(number))
	if !ok || base == "" || request.HeadRefOid == "" {
		return "", "", fmt.Errorf("%w: unexpected pull request %s at %q", ErrHandoff, request.HeadRefOid, request.URL)
	}

	name := strings.TrimSuffix(path.Base(base), ".git") + "-pr-" + strconv.Itoa(number)

	refspec := "refs/pull/" + strconv.Itoa(number) + "/head"
	if err := owner.run(ctx, nil, io.Discard, "fetch", "--quiet", "--no-tags", base, refspec); err != nil {
		return "", "", err
	}

	return request.HeadRefOid, name, nil
}

func viewPullRequest(ctx context.Context, dir, ghProgram string, number int) (pullRequest, error) {
	var request pullRequest

	err := ghJSON(ctx, dir, ghProgram, &request, "pr", "view", strconv.Itoa(number), "--json", "headRefOid,url")

	return request, err
}

// PullRequest is one open pull request as ListPullRequests reports it. Every
// text field is written by others.
type PullRequest struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Branch  string `json:"headRefName"`
	IsDraft bool   `json:"isDraft"`
	Author  struct {
		Login string `json:"login"`
	} `json:"author"`
}

// ListPullRequests returns up to limit open pull requests of the repository
// in dir.
func ListPullRequests(ctx context.Context, dir, ghProgram string, limit int) ([]PullRequest, error) {
	var requests []PullRequest

	err := ghJSON(ctx, dir, ghProgram, &requests,
		"pr", "list", "--limit", strconv.Itoa(limit), "--json", "number,title,author,headRefName,isDraft")

	return requests, err
}

// ghJSON runs gh in dir and decodes its stdout into result.
func ghJSON(ctx context.Context, dir, ghProgram string, result any, args ...string) error {
	//nolint:gosec // gh with arguments chosen by this package
	cmd := exec.CommandContext(ctx, ghProgram, args...)
	cmd.Dir = dir
	// gh would otherwise wait on the terminal, for example to pick a default repository.
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")

	// stderr stays apart because gh warnings there would break the JSON.
	var stdout, stderr bytes.Buffer

	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	command := strings.Join(args[:min(len(args), 3)], " ") //nolint:mnd // gh pr <verb> [number]

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: gh %s: %w: %s", ErrHandoff, command, err, strings.TrimSpace(stderr.String()))
	}

	if err := json.Unmarshal(stdout.Bytes(), result); err != nil {
		return fmt.Errorf("parsing gh %s: %w", command, err)
	}

	return nil
}
