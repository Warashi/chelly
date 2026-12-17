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
	"archive/tar"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	archiveFields  = 3
	executableMode = "100755"
	executablePerm = 0o755
	regularPerm    = 0o644
)

// Archive writes the regular files of the clone's HEAD below paths, or every
// file without paths, to Out as a tar. The files are read from Git objects,
// so neither the work tree nor the clone's filters and attributes change them.
func (h *Handoffs) Archive(ctx context.Context, name string, paths []string) error {
	owner, err := h.open(ctx)
	if err != nil {
		return err
	}

	rec, err := load(ctx, owner, name)
	if err != nil {
		return err
	}

	reader, writer := io.Pipe()
	done := make(chan error, 1)

	go func() {
		err := writeTar(reader, h.Out)
		// A failed tar stops the script through its broken stdout.
		_ = reader.CloseWithError(err)

		done <- err
	}()

	runErr := h.runScript(ctx, "archive", rec.clone, paths, nil, writer)
	_ = writer.CloseWithError(runErr)

	tarErr := <-done

	if runErr != nil {
		return runErr
	}

	return tarErr
}

// writeTar turns the records of archive.sh into tar entries.
func writeTar(records io.Reader, out io.Writer) error {
	input := bufio.NewReader(records)
	archive := tar.NewWriter(out)

	for {
		line, err := input.ReadString('\n')
		if errors.Is(err, io.EOF) && line == "" {
			break
		}

		if err != nil {
			return fmt.Errorf("reading archive record: %w", err)
		}

		header, err := archiveHeader(strings.TrimSuffix(line, "\n"))
		if err != nil {
			return err
		}

		if err := writeEntry(archive, input, header); err != nil {
			return err
		}
	}

	if err := archive.Close(); err != nil {
		return fmt.Errorf("closing tar: %w", err)
	}

	return nil
}

// writeEntry copies the content of one record, which ends with a newline.
func writeEntry(archive *tar.Writer, input *bufio.Reader, header *tar.Header) error {
	if err := archive.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header of %s: %w", header.Name, err)
	}

	if _, err := io.CopyN(archive, input, header.Size); err != nil {
		return fmt.Errorf("writing %s: %w", header.Name, err)
	}

	if end, err := input.ReadByte(); err != nil || end != '\n' {
		return fmt.Errorf("%w: archive record of %s is not terminated", ErrHandoff, header.Name)
	}

	return nil
}

func archiveHeader(line string) (*tar.Header, error) {
	fields := strings.SplitN(line, " ", archiveFields)
	if len(fields) != archiveFields {
		return nil, fmt.Errorf("%w: unexpected archive record %q", ErrHandoff, line)
	}

	size, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: unexpected archive record %q", ErrHandoff, line)
	}

	path := fields[2]
	if strings.HasPrefix(path, "\"") {
		// Go's escapes include the C-style ones and octal bytes Git quotes with.
		path, err = strconv.Unquote(path)
		if err != nil {
			return nil, fmt.Errorf("%w: unexpected archive path %q", ErrHandoff, fields[2])
		}
	}

	mode := int64(regularPerm)
	if fields[1] == executableMode {
		mode = executablePerm
	}

	//nolint:exhaustruct // ownership, links, and devices do not apply to Git blobs
	return &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     path,
		Mode:     mode,
		Size:     size,
		ModTime:  time.Unix(0, 0),
		Format:   tar.FormatPAX,
	}, nil
}
