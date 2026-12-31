package policy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ScanGitRef reads recognized policy files at a local Git ref or commit OID
// without modifying the repository or invoking configured filters.
func ScanGitRef(ctx context.Context, repoDir, ref string) (map[string][]byte, error) {
	if repoDir == "" || ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsRune(ref, 0) {
		return nil, errors.New("invalid git baseline reference")
	}
	lsCmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", repoDir, "ls-tree", "-r", "-z", "--full-tree", ref)
	lsOut, err := lsCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read git baseline tree: %w", err)
	}
	type blobRef struct {
		path string
		oid  string
	}
	var refs []blobRef
	entries := 0
	for len(lsOut) > 0 {
		nul := bytes.IndexByte(lsOut, 0)
		var entry []byte
		if nul < 0 {
			entry, lsOut = lsOut, nil
		} else {
			entry, lsOut = lsOut[:nul], lsOut[nul+1:]
		}
		if len(entry) == 0 {
			continue
		}
		entries++
		if entries > maxEntries {
			return nil, errLimit
		}
		meta, rawPath, ok := bytes.Cut(entry, []byte{'\t'})
		if !ok {
			continue
		}
		fields := strings.Fields(string(meta))
		if len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		// Accept only regular file blobs (skip symlinks 120000 and gitlinks 160000).
		if fields[0] != "100644" && fields[0] != "100755" {
			continue
		}
		p := string(rawPath)
		if !utf8.ValidString(p) || isIgnoredDir(p) || strings.Count(p, "/") > maxDepth {
			continue
		}
		if FileKind(p) == "" {
			continue
		}
		refs = append(refs, blobRef{path: p, oid: fields[2]})
		if len(refs) > maxFiles {
			return nil, errLimit
		}
	}

	out := make(map[string][]byte, len(refs))
	if len(refs) == 0 {
		return out, nil
	}

	var stdin bytes.Buffer
	for _, r := range refs {
		stdin.WriteString(r.oid)
		stdin.WriteByte('\n')
	}
	catCmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", repoDir, "cat-file", "--batch")
	catCmd.Stdin = &stdin
	stdout, err := catCmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("read git baseline blobs: %w", err)
	}
	if err := catCmd.Start(); err != nil {
		return nil, fmt.Errorf("read git baseline blobs: %w", err)
	}
	reader := bufio.NewReader(stdout)
	total := 0
	for _, r := range refs {
		header, err := reader.ReadString('\n')
		if err != nil {
			_ = catCmd.Wait()
			return nil, fmt.Errorf("read git baseline blob header: %w", err)
		}
		parts := strings.Fields(strings.TrimRight(header, "\r\n"))
		if len(parts) < 3 || parts[1] != "blob" {
			_ = catCmd.Wait()
			return nil, fmt.Errorf("unexpected git blob header for %s", r.path)
		}
		size, err := strconv.Atoi(parts[2])
		if err != nil || size < 0 {
			_ = catCmd.Wait()
			return nil, fmt.Errorf("invalid git blob size for %s", r.path)
		}
		if size > maxFileBytes || total+size > maxTotalBytes {
			_ = catCmd.Process.Kill()
			_ = catCmd.Wait()
			return nil, errLimit
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(reader, data); err != nil {
			_ = catCmd.Wait()
			return nil, fmt.Errorf("read git baseline blob body: %w", err)
		}
		// git cat-file --batch appends a single trailing LF after each object body.
		if b, err := reader.ReadByte(); err != nil || b != '\n' {
			_ = catCmd.Wait()
			return nil, fmt.Errorf("malformed git batch framing for %s", r.path)
		}
		total += size
		out[r.path] = data
	}
	if err := catCmd.Wait(); err != nil {
		return nil, fmt.Errorf("read git baseline blobs: %w", err)
	}
	return out, nil
}
