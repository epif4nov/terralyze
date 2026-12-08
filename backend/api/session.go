package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/epif4nov/terralyze/backend/parser"
)

type operation struct {
	ID       string   `json:"operation_id"`
	Resource string   `json:"resource"`
	Action   string   `json:"action"`
	Status   string   `json:"status"`
	Start    string   `json:"start,omitempty"`
	End      string   `json:"end,omitempty"`
	Duration *int64   `json:"duration_ms"`
	Events   []string `json:"event_ids"`
}

var errStorageLimit = errors.New("analysis storage limit exceeded")

type builder struct {
	files             *sessionFiles
	data, search      *bufio.Writer
	entries           []eventIndex
	written, searched int64
	pending           *parser.Event
	ops               []operation
	active            map[string]int
	hasJSON           bool
}

func (s *sessionStore) newBuilder() (*builder, error) {
	files, err := s.createFiles()
	if err != nil {
		return nil, err
	}
	return &builder{files: files, data: bufio.NewWriterSize(files.data, 64<<10), search: bufio.NewWriterSize(files.search, 64<<10), active: make(map[string]int)}, nil
}

func (b *builder) flush() error {
	ev := b.pending
	if ev == nil {
		return nil
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	key := strings.ToLower(ev.Message + " " + ev.Resource)
	size := int64(len(raw) + 1 + len(key))
	if b.files.reserved+size > 250_000_000 {
		return errStorageLimit
	}
	if !b.files.reserve(size) {
		return errStoreFull
	}
	b.entries = append(b.entries, eventIndex{line: int32(ev.Line), data: int32(b.written), search: int32(b.searched), level: levelCode(ev.Severity)})
	if _, err = b.data.Write(raw); err != nil {
		return err
	}
	if err = b.data.WriteByte('\n'); err != nil {
		return err
	}
	if _, err = b.search.WriteString(key); err != nil {
		return err
	}
	b.written += int64(len(raw) + 1)
	b.searched += int64(len(key))
	b.pending = nil
	return nil
}

func (b *builder) finish() error {
	if err := b.flush(); err != nil {
		return err
	}
	if err := b.data.Flush(); err != nil {
		return err
	}
	if err := b.search.Flush(); err != nil {
		return err
	}
	return b.files.close()
}
func (b *builder) add(e parser.Event) error {
	if len(e.JSON) > 0 {
		b.hasJSON = true
	}
	if e.Type != "" && e.Resource != "" {
		parts := strings.Split(e.Type, "_")
		if len(parts) == 2 && (parts[0] == "apply" || parts[0] == "refresh" || parts[0] == "provision") {
			key := parts[0] + "\x00" + e.Resource + "\x00" + e.Provisioner
			idx, ok := b.active[key]
			phase := parts[1]
			if phase == "start" || ((phase == "complete" || phase == "errored") && !ok) {
				if len(b.ops) >= 50000 {
					return errStorageLimit
				}
				idx = len(b.ops)
				b.ops = append(b.ops, operation{ID: e.ID, Resource: e.Resource, Action: e.Action, Status: "unknown", Events: []string{}})
				if phase == "start" {
					b.active[key] = idx
					ok = true
				}
			}
			if ok || phase == "complete" || phase == "errored" {
				op := &b.ops[idx]
				if op.Action == "" {
					op.Action = parts[0]
				}
				op.Events = append(op.Events, e.ID)
				e.OperationID = op.ID
				if phase == "start" {
					op.Start = e.Timestamp
					op.Status = "running"
				} else if phase == "complete" || phase == "errored" {
					delete(b.active, key)
					op.End = e.Timestamp
					op.Status = "success"
					if phase == "errored" {
						op.Status = "error"
					}
					a, x := time.Parse(time.RFC3339Nano, op.Start)
					z, y := time.Parse(time.RFC3339Nano, op.End)
					if x == nil && y == nil && !z.Before(a) {
						ms := z.Sub(a).Milliseconds()
						op.Duration = &ms
					}
				}
			}
		}
	}
	if b.pending != nil && e.OperationID == "" && b.pending.OperationID == "" &&
		b.pending.Type == e.Type && b.pending.Message == e.Message &&
		b.pending.Severity == e.Severity && b.pending.Resource == e.Resource &&
		b.pending.Timestamp == e.Timestamp && bytes.Equal(b.pending.JSON, e.JSON) &&
		e.Line == b.pending.LineEnd+1 {
		b.pending.LineEnd = e.Line
		b.pending.RepeatCount++
		return nil
	}
	if err := b.flush(); err != nil {
		return err
	}
	b.pending = &e
	return nil
}
