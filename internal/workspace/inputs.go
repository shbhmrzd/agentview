package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

const (
	maxInputFiles = 10000
	maxInputBytes = 256 << 20
	maxFileBytes  = 32 << 20
)

var (
	errInputLimit = errors.New("verification input limit exceeded")
	errInputRead  = errors.New("verification inputs incomplete: check Git filters, index entries and file types")
	errInputDrift = errors.New("checkout or verification inputs changed during observation; retry")
)

// InputFingerprint returns a private equality key, not proof of a check run.
// Observe twice with fresh Git inventories and independent file reads. Matching
// observations cannot exclude a transient change between samples.
func (c *CurrentIdentity) InputFingerprint(ctx context.Context) (string, error) {
	if c == nil || c.OID() == "" {
		return "", errInputRead
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	inventory, err := c.listInputs(ctx)
	if err != nil {
		return "", err
	}
	var previous string
	for range 2 {
		key, err := c.readInputs(ctx, inventory)
		if err != nil {
			return "", err
		}
		if previous != "" && previous != key {
			return "", errInputDrift
		}
		// Bracket each content read with the same complete index and file list.
		next, err := c.listInputs(ctx)
		if err != nil {
			return "", err
		}
		if next != inventory {
			return "", errInputDrift
		}
		previous = key
	}
	if !c.Unchanged(ctx) || ctx.Err() != nil {
		return "", errInputDrift
	}
	return previous, nil
}

// Length-prefix every variable field, including Git paths with tabs or newlines.
func inputField(h hash.Hash, value string) {
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(value))))
	io.WriteString(h, value)
}

type inputInventory struct {
	index, untracked, staged string
}

func (c *CurrentIdentity) listInputs(ctx context.Context) (inputInventory, error) {
	var lists inputInventory
	if err := ctx.Err(); err != nil {
		return lists, err
	}
	if !c.Unchanged(ctx) {
		return lists, errInputDrift
	}
	if checkFilters(ctx, c.git, c.root) != nil {
		return lists, errInputRead
	}
	for _, query := range []struct {
		dest *string
		args []string
	}{
		{&lists.index, []string{"ls-files", "-z", "--stage", "-v", "--cached", "--"}},
		{&lists.untracked, []string{"ls-files", "-z", "--others", "--exclude-standard", "--"}},
		// ls-files gives intent-to-add the same blob ID as a staged empty file.
		{&lists.staged, []string{"diff", "--cached", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--ita-invisible-in-index", c.OID(), "--"}},
	} {
		raw, err := c.git.run(ctx, c.root, query.args...)
		if errors.Is(err, errOutputLimit) {
			return lists, errInputLimit
		}
		if err != nil || (len(raw) > 0 && raw[len(raw)-1] != 0) {
			return lists, errInputRead
		}
		*query.dest = string(raw)
	}
	return lists, nil
}

func (c *CurrentIdentity) readInputs(ctx context.Context, inventory inputInventory) (string, error) {
	root, err := os.OpenRoot(c.root)
	if err != nil {
		return "", errInputRead
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(info, c.checkout.physical) {
		return "", errInputDrift
	}
	h := sha256.New()
	inputField(h, "agentview.inputs.v1")
	inputField(h, c.root)
	if !writeDirectoryID(h, info) || !writeDirectoryID(h, c.common) {
		return "", errInputRead
	}
	inputField(h, c.checkout.ref)
	inputField(h, c.OID())
	inputField(h, inventory.staged)
	seen := make(map[string]bool)
	remaining := int64(maxInputBytes)
	buf := make([]byte, 64<<10)
	for i, raw := range []string{inventory.index, inventory.untracked} {
		tracked := i == 0
		for len(raw) > 0 {
			record, rest, _ := strings.Cut(raw, "\x00")
			raw = rest
			path, header, ok := inputEntry(record, tracked, len(c.OID()))
			if !ok || seen[path] {
				return "", errInputRead
			}
			if len(seen) >= maxInputFiles {
				return "", errInputLimit
			}
			seen[path] = true
			inputField(h, header)
			inputField(h, path)
			if err := hashInput(ctx, root, path, tracked, h, &remaining, buf); err != nil {
				return "", err
			}
		}
	}
	return "v1:" + hex.EncodeToString(h.Sum(nil)), nil
}

func inputEntry(record string, tracked bool, width int) (string, string, bool) {
	path, header := record, "untracked"
	if tracked {
		var ok bool
		header, path, ok = strings.Cut(record, "\t")
		fields := strings.SplitN(header, " ", 4)
		// Reject skip-worktree, assume-unchanged, conflicts, links and gitlinks.
		if !ok || len(fields) != 4 || fields[0] != "H" || fields[3] != "0" ||
			(fields[1] != "100644" && fields[1] != "100755") ||
			len(fields[2]) != width || !isCommitID(fields[2]) {
			return "", "", false
		}
	}
	return path, header, path != "." && fs.ValidPath(path) && len(path) <= 4096 && strings.Count(path, "/") < 64
}

func hashInput(ctx context.Context, root *os.Root, path string, tracked bool, h hash.Hash, remaining *int64, buf []byte) error {
	if ctx.Err() != nil {
		return errInputRead
	}
	for i := range path {
		if path[i] != '/' {
			continue
		}
		parent, err := root.Lstat(path[:i])
		if tracked && errors.Is(err, fs.ErrNotExist) {
			inputField(h, "deleted")
			return nil
		}
		if err != nil || !parent.IsDir() {
			return errInputRead
		}
	}
	before, err := root.Lstat(path)
	if tracked && errors.Is(err, fs.ErrNotExist) {
		inputField(h, "deleted")
		return nil
	}
	if err != nil || !before.Mode().IsRegular() {
		return errInputRead
	}
	size := before.Size()
	if size < 0 || size > maxFileBytes || size > *remaining {
		return errInputLimit
	}
	*remaining -= size
	f, err := openInput(root, path)
	if err != nil {
		return errInputRead
	}
	defer f.Close()
	same := func(info os.FileInfo, err error) bool {
		return err == nil && os.SameFile(before, info) && before.Mode() == info.Mode() &&
			size == info.Size() && before.ModTime().Equal(info.ModTime())
	}
	if !same(f.Stat()) {
		return errInputDrift
	}
	inputField(h, "regular")
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(before.Mode().Perm())))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(size)))
	for left := size; left > 0; {
		chunk := buf[:min(int64(len(buf)), left)]
		if _, err := io.ReadFull(f, chunk); err != nil || ctx.Err() != nil {
			return errInputRead
		}
		h.Write(chunk)
		left -= int64(len(chunk))
	}
	if !same(f.Stat()) || !same(root.Lstat(path)) {
		return errInputDrift
	}
	return nil
}
