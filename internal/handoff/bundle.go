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
	"os"
)

// withBundle writes a bundle of revs from the owner's repository to a
// temporary file and passes it, opened for reading, to use.
func withBundle(ctx context.Context, owner repo, revs []string, use func(io.Reader) error) error {
	tmp, err := os.CreateTemp("", "chelly-handoff-*.bundle")
	if err != nil {
		return fmt.Errorf("creating bundle file: %w", err)
	}

	path := tmp.Name()

	defer func() { _ = os.Remove(path) }()

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing bundle file: %w", err)
	}

	create := append([]string{"bundle", "create", "--quiet", path}, revs...)
	if err := owner.run(ctx, nil, io.Discard, create...); err != nil {
		return err
	}

	bundle, err := os.Open(path) //nolint:gosec // the temporary file created above
	if err != nil {
		return fmt.Errorf("opening bundle file: %w", err)
	}

	defer func() { _ = bundle.Close() }()

	return use(bundle)
}
