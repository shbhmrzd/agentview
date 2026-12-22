package dashboard

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// Only the Mac companion owns inbox.json. Stable IDs travel over its private
// pipes. The dashboard can address only an exact, current navigation target.
type reviewCommand struct {
	ID       string `json:"id"`
	Nonce    string `json:"nonce"`
	Reviewed bool   `json:"reviewed"`
}
type reviewRequest struct {
	target  string
	command reviewCommand
	result  chan int
}
type reviewBridge struct {
	requests chan *reviewRequest
	mu       sync.Mutex
	states   map[string]bool
	pending  *reviewRequest
}

func newReviewBridge() *reviewBridge {
	return &reviewBridge{requests: make(chan *reviewRequest)}
}

var reviewKey = regexp.MustCompile("^[0-9a-f]{32}$")

func decodeRequest(data []byte, dst any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}

// Stop on malformed frames or EOF. Never log the parent pipe.
func (b *reviewBridge) read(in io.Reader) {
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 1024), 16<<10)
	for scan.Scan() {
		var frame struct {
			States map[string]bool
			Ack    string
			OK     *bool
		}
		if !decodeRequest(scan.Bytes(), &frame) || frame.States == nil || len(frame.States) > maxInboxItems || (frame.Ack != "") != (frame.OK != nil) || frame.Ack != "" && !reviewKey.MatchString(frame.Ack) {
			return
		}
		for id := range frame.States {
			if !reviewKey.MatchString(id) {
				return
			}
		}
		b.mu.Lock()
		b.states = frame.States
		if p := b.pending; p != nil && frame.Ack == p.command.Nonce && p.command.ID != "" {
			status := http.StatusServiceUnavailable
			if value, ok := b.states[p.command.ID]; ok && *frame.OK && value == p.command.Reviewed {
				status = http.StatusOK
			}
			p.result <- status
			b.pending = nil
		}
		b.mu.Unlock()
	}
}

func (b *reviewBridge) project(sessions []Session) map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := make(map[string]bool)
	for i := range sessions {
		s := &sessions[i]
		if reviewed, ok := b.states[s.inboxID]; ok && s.MenuTarget != "" && s.inboxReady && s.Status == "watching" {
			result[s.MenuTarget] = reviewed
		}
	}
	return result
}

// Resolve against the frame being sent, never a previously cached source.
// Nothing is queued for replay on a later heartbeat.
func (b *reviewBridge) command(p *reviewRequest, rows []inboxItem) *reviewCommand {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending != p {
		return nil
	}
	for _, row := range rows {
		if _, known := b.states[row.ID]; known && row.Target == p.target {
			p.command.ID = row.ID
			return &p.command
		}
	}
	b.pending = nil
	p.result <- http.StatusConflict
	return nil
}

func (b *reviewBridge) submit(r *http.Request, target string, reviewed bool) int {
	var nonce [16]byte
	rand.Read(nonce[:])
	p := &reviewRequest{target: target, command: reviewCommand{Nonce: hex.EncodeToString(nonce[:]), Reviewed: reviewed}, result: make(chan int, 1)}
	b.mu.Lock()
	if b.pending != nil {
		b.mu.Unlock()
		return http.StatusTooManyRequests
	}
	b.pending = p
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.pending == p {
			b.pending = nil
		}
		b.mu.Unlock()
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case b.requests <- p:
	case <-timer.C:
		return http.StatusServiceUnavailable
	case <-r.Context().Done():
		return http.StatusServiceUnavailable
	}
	select {
	case status := <-p.result:
		return status
	case <-timer.C:
		return http.StatusServiceUnavailable
	case <-r.Context().Done():
		return http.StatusServiceUnavailable
	}
}

func (s *Server) reviewFailure(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Authorization") != "Bearer "+s.token {
		http.Error(w, "same-origin dashboard required", http.StatusForbidden)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		http.Error(w, "expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	var change struct {
		Target   string `json:"target"`
		Reviewed *bool  `json:"reviewed"`
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
	if err != nil || !decodeRequest(data, &change) || change.Reviewed == nil || !reviewKey.MatchString(change.Target) {
		http.Error(w, "invalid review", http.StatusBadRequest)
		return
	}
	if status := s.reviews.submit(r, change.Target, *change.Reviewed); status != http.StatusOK {
		http.Error(w, "could not confirm this review; refresh the inbox", status)
		return
	}
	writeJSON(w, change)
}
