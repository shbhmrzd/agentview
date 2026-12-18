package observe

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

// SourceMetadata is an independent observation of an adjacent metadata file.
// Its observation and modification times do not establish transcript atomicity.
type SourceMetadata struct {
	Status     string `json:"status"`
	Title      string `json:"title,omitempty"`
	Workspace  string `json:"workspace,omitempty"`
	ModifiedAt string `json:"modified_at,omitempty"`
	ObservedAt string `json:"observed_at"`
	Detail     string `json:"detail"`
}

func (d *Directory) addSnapshot(path string, info os.FileInfo, initial bool) (*directorySource, error) {
	r, err := NewSnapshotReader(path, d.options.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	r.validate = validRovo
	if d.options.Inspect {
		r.Freeze()
	}
	n, err := NewNormalizerWithOptions("rovo", d.options.Normalizer)
	if err != nil {
		return nil, err
	}
	s := &directorySource{snapshot: r, normalizer: n, info: info, initial: initial, dirty: true, seen: d.scanID}
	d.markRovoMetadata(s)
	d.sources[path] = s
	d.order = append(d.order, s)
	return s, nil
}

func (d *Directory) markRovoMetadata(s *directorySource) {
	info, _ := os.Lstat(filepath.Join(filepath.Dir(s.snapshot.path), "metadata.json"))
	changed := !s.metadataSeen || (info == nil) != (s.metadataInfo == nil)
	if info != nil && s.metadataInfo != nil {
		changed = changed || !os.SameFile(info, s.metadataInfo) || info.Size() != s.metadataInfo.Size() || !info.ModTime().Equal(s.metadataInfo.ModTime()) || info.Mode() != s.metadataInfo.Mode()
	}
	s.metadataInfo, s.metadataSeen = info, true
	s.metadataDirty = s.metadataDirty || changed
}

func (d *Directory) readSnapshot(s *directorySource, emit func(Event) error, batchEmit func([]Event) error) error {
	dirty := s.dirty
	s.dirty = false
	if dirty {
		err := d.safePath(s.snapshot.path)
		var batch Batch
		if err == nil {
			batch, err = s.snapshot.ReadBatch()
		}
		if err != nil {
			if !s.failed {
				if emitErr := d.sourceNotice(s, "source.unavailable", "Snapshot source is unavailable; last accepted projection retained.", emit); emitErr != nil {
					return emitErr
				}
			}
			s.failed = true
			if d.options.Inspect {
				s.done, d.inspectError = true, true
			}
			return nil
		}
		wasFailed := s.failed
		s.failed = false
		for _, record := range batch.Records {
			phase := "snapshot_update"
			if !s.ready {
				phase = "history"
				if !s.initial {
					phase = "discovered_history"
				}
			}
			events := s.normalizer.Normalize(record, time.Now())
			if record.Diagnostic == "snapshot.unstable" {
				s.dirty = true // Retry even if the next scan sees unchanged stat data.
			}
			if record.Diagnostic != "" && record.Diagnostic != "snapshot.recovered" && d.options.Inspect {
				d.inspectError = true
			}
			for i := range events {
				events[i].ObservationPhase = phase
				events[i].SourceModifiedAt = s.info.ModTime().UTC().Format(time.RFC3339Nano)
			}
			if !(s.initial && d.options.History == "none" && phase == "history" && record.Diagnostic == "") {
				if batchEmit != nil {
					if err := batchEmit(events); err != nil {
						return err
					}
				} else {
					for _, event := range events {
						if err := emit(event); err != nil {
							return err
						}
					}
				}
			}
			if record.Diagnostic == "" {
				s.metadataDirty = true
				if !s.ready {
					s.ready = true
					if err := d.sourceNotice(s, "source.ready", "Initial snapshot accepted; process state remains unknown.", emit); err != nil {
						return err
					}
				}
			}
		}
		if wasFailed {
			// Publish recovery after the complete accepted projection: its new
			// generation must not reset consumers before the batch is committed.
			if err := d.sourceNotice(s, "source.available", "Snapshot file can be read again; validation determines projection health.", emit); err != nil {
				return err
			}
		}
	}
	if s.metadataDirty && s.ready {
		s.metadataDirty = false
		metadata := d.rovoMetadata(s.snapshot.path)
		for _, event := range s.normalizer.Normalize(Record{Source: s.snapshot.Location(), Diagnostic: "source.metadata"}, time.Now()) {
			event.Metadata = metadata
			event.Detail = metadata.Detail
			if event.WorkingDirectory == "" {
				event.WorkingDirectory = metadata.Workspace
			}
			if err := emit(event); err != nil {
				return err
			}
		}
	}
	if d.options.Inspect {
		s.done = true
	}
	return nil
}

func (d *Directory) rovoMetadata(contextPath string) *SourceMetadata {
	m := &SourceMetadata{Status: "unavailable", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Detail: "Metadata is read separately; it is not an atomic transcript/title update."}
	path := filepath.Join(filepath.Dir(contextPath), "metadata.json")
	if err := d.safePath(path); err != nil {
		if os.IsNotExist(err) {
			m.Status = "missing"
		}
		return m
	}
	f, err := openSource(path)
	if err != nil {
		return m
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() {
		return m
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	after, statErr := f.Stat()
	current, pathErr := os.Lstat(path)
	if err != nil || statErr != nil || pathErr != nil || !os.SameFile(before, current) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return m
	}
	var fields struct {
		Title     *string `json:"title"`
		Workspace *string `json:"workspace_path"`
	}
	if len(data) > 65536 || json.Unmarshal(data, &fields) != nil || bytes.Equal(bytes.TrimSpace(data), []byte("null")) || fields.Title != nil && len(*fields.Title) > 4096 || fields.Workspace != nil && len(*fields.Workspace) > 4096 {
		m.Status = "invalid"
		return m
	}
	m.Status, m.ModifiedAt = "available", before.ModTime().UTC().Format(time.RFC3339Nano)
	if fields.Title != nil && d.options.Normalizer.IncludeContent {
		m.Title = *fields.Title
	}
	if fields.Workspace != nil {
		m.Workspace = *fields.Workspace
	}
	return m
}
