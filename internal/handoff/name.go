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

// Package handoff moves Git history between the owner's repository and
// isolated agent clones kept under the handoff workspace root.
package handoff

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const (
	idPrefix = "x-"
	// An ID becomes one path element (at most 255 bytes) together with the
	// suffix of the temporary bundle file written next to it.
	idMaxBytes = 200
)

// ErrInvalidName is returned when a handoff name cannot be turned into an ID.
var ErrInvalidName = errors.New("invalid handoff name")

// ErrNotID is returned when a string is not an ID that ID would produce.
var ErrNotID = errors.New("not a handoff id")

var (
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	hexIDPattern = regexp.MustCompile(`^x-(?:[0-9a-f]{2})+$`)
)

// ID returns the identifier of name, used as the workspace directory, the
// remote name suffix, and the bundle file name. Names that are safe in all of
// those places are used as is; any other name is hex-encoded behind the "x-"
// prefix so that it can be turned back by Name.
func ID(name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%w: empty", ErrInvalidName)
	}

	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("%w %q: must not contain control characters", ErrInvalidName, name)
	}

	if isPlainID(name) {
		return name, nil
	}

	id := idPrefix + hex.EncodeToString([]byte(name))
	if len(id) > idMaxBytes {
		return "", fmt.Errorf("%w %q: too long", ErrInvalidName, name)
	}

	return id, nil
}

// Name returns the name whose ID is handoffID.
func Name(handoffID string) (string, error) {
	candidate := handoffID

	if hexIDPattern.MatchString(handoffID) {
		decoded, err := hex.DecodeString(strings.TrimPrefix(handoffID, idPrefix))
		if err != nil {
			return "", fmt.Errorf("%w %q: %w", ErrNotID, handoffID, err)
		}

		candidate = string(decoded)
	}

	// Only an ID that maps back to itself names a clone; other shapes were
	// never produced by ID.
	if again, err := ID(candidate); err != nil || again != handoffID {
		return "", fmt.Errorf("%w %q", ErrNotID, handoffID)
	}

	return candidate, nil
}

// isPlainID reports whether name can be used unchanged: it matches the
// portable path element pattern, cannot be confused with a hex-encoded ID, and
// forms a valid Git ref component inside "refs/remotes/handoff-<name>/".
func isPlainID(name string) bool {
	return namePattern.MatchString(name) &&
		!strings.HasPrefix(name, idPrefix) &&
		!strings.Contains(name, "..") &&
		!strings.HasSuffix(name, ".") &&
		!strings.HasSuffix(name, ".lock")
}
