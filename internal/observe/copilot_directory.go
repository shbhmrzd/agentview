package observe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxCopilotHeader = 64 * 1024

var errCopilotIncomplete = errors.New("incomplete Copilot session header")
var errCopilotUnsupported = errors.New("unsupported Copilot session header")

type copilotSkipped struct {
	incomplete, unsupported int
}

func (s copilotSkipped) detail() string {
	return fmt.Sprintf("Copilot session headers skipped: %d incomplete, %d unsupported or mismatched. Expected session.start matching the folder on the first complete line (up to 64 KiB or --max-record-bytes if smaller).", s.incomplete, s.unsupported)
}

// The directory contract is stricter than --file. Never infer a session ID
// from a folder or consume a whole transcript to search for a later match.
func validateCopilotHeader(f *os.File, expected string, maxRecord int) error {
	limit := min(maxRecord, maxCopilotHeader)
	first := bufio.NewReader(io.NewSectionReader(f, 0, int64(limit)+1))
	line, err := first.ReadBytes('\n')
	if errors.Is(err, io.EOF) {
		if len(line) > limit {
			return errCopilotUnsupported
		}
		return errCopilotIncomplete
	}
	if err != nil {
		return err
	}
	decoder := copilotDecoder{}
	events := decoder.Decode(Record{Data: line}, Event{})
	if len(events) != 1 || events[0].Kind != "session.metadata" || events[0].SessionID != expected {
		return errCopilotUnsupported
	}
	return nil
}

func (d *Directory) checkCopilotCandidate(path string, info os.FileInfo) error {
	if err := d.safePath(path); err != nil {
		return err
	}
	f, err := openSource(path)
	if err != nil {
		return err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return errors.New("Copilot source changed during discovery")
	}
	return validateCopilotHeader(f, filepath.Base(filepath.Dir(path)), d.options.MaxRecordBytes)
}

// Independently opened dashboard history and export readers need exactly the
// same rules as the live observer, even after an observed file is replaced.
func bindCopilotSource(root string, r *Reader, n *Normalizer) error {
	decoder, ok := n.decoder.(*copilotDecoder)
	if !ok {
		return nil
	}
	parent := filepath.Dir(r.path)
	expected := filepath.Base(parent)
	if filepath.Dir(parent) != filepath.Clean(root) || strings.HasPrefix(expected, ".") || filepath.Base(r.path) != "events.jsonl" {
		return errors.New("expected a direct Copilot session-state transcript")
	}
	decoder.expectedID = expected
	limit := r.maxRecord
	r.validateHeader = func(f *os.File) error { return validateCopilotHeader(f, expected, limit) }
	return nil
}
