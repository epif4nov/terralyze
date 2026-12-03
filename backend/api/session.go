package api

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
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
type session struct {
	mu      sync.RWMutex
	expires time.Time
	path    string
	ops     []operation
	gone    bool
}
type sessionStore struct {
	mu       sync.RWMutex
	sessions map[string]*session
}

func newStore() *sessionStore { return &sessionStore{sessions: make(map[string]*session)} }
func (s *sessionStore) put(id string, entry *session) {
	s.mu.Lock()
	s.sessions[id] = entry
	s.mu.Unlock()
	time.AfterFunc(time.Until(entry.expires), func() {
		entry.mu.Lock()
		if !entry.gone {
			entry.gone = true
			_ = os.Remove(entry.path)
			entry.ops = nil
		}
		entry.mu.Unlock()
		time.AfterFunc(15*time.Minute, func() { s.mu.Lock(); delete(s.sessions, id); s.mu.Unlock() })
	})
}
func (s *sessionStore) get(id string) *session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessions[id]
}
func (s *sessionStore) serve(w http.ResponseWriter, r *http.Request) {
	entry := s.get(r.PathValue("id"))
	if entry == nil {
		writeError(w, 404, "not_found", "Анализ не найден.")
		return
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if !entry.gone && !time.Now().Before(entry.expires) {
		entry.gone = true
		_ = os.Remove(entry.path)
		entry.ops = nil
	}
	if r.Method == http.MethodDelete {
		if !entry.gone {
			entry.gone = true
			_ = os.Remove(entry.path)
			entry.ops = nil
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(204)
		return
	}
	if entry.gone {
		writeError(w, 410, "analysis_expired", "Срок анализа истёк.")
		return
	}
	if r.PathValue("event") != "" {
		entry.detail(w, r.PathValue("event"))
		return
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 500 {
			writeError(w, 400, "invalid_query", "Неверный размер страницы.")
			return
		}
		limit = n
	}
	level := r.URL.Query().Get("level")
	query := strings.ToLower(r.URL.Query().Get("query"))
	if level != "" && level != "error" && level != "warning" && level != "info" {
		writeError(w, 400, "invalid_query", "Неверный уровень события.")
		return
	}
	kind := r.PathValue("kind")
	if kind == "operations" && (level != "" || query != "") {
		writeError(w, 400, "invalid_query", "Неверный фильтр.")
		return
	}
	if kind != "operations" && kind != "events" {
		writeError(w, 404, "not_found", "Не найдено.")
		return
	}
	offset := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		raw, e := base64.RawURLEncoding.DecodeString(c)
		var v struct {
			Offset int    `json:"o"`
			Level  string `json:"l"`
			Query  string `json:"q"`
			Kind   string `json:"k"`
		}
		if e != nil || json.Unmarshal(raw, &v) != nil || v.Offset < 0 || v.Level != level || v.Query != query || v.Kind != kind {
			writeError(w, 400, "invalid_query", "Неверный курсор.")
			return
		}
		offset = v.Offset
	}
	items := make([]any, 0, limit)
	next := false
	count := 0
	add := func(v any) {
		if count >= offset && len(items) < limit {
			items = append(items, v)
		} else if count >= offset+limit {
			next = true
		}
		count++
	}
	if kind == "operations" {
		for _, op := range entry.ops {
			add(op)
			if next {
				break
			}
		}
	} else {
		err := entry.scan(func(ev parser.Event) bool {
			if (level == "" || ev.Severity == level) && (query == "" || strings.Contains(strings.ToLower(ev.Message+" "+ev.Resource), query)) {
				add(ev)
			}
			return !next
		})
		if err != nil {
			writeError(w, 500, "internal_error", "Не удалось прочитать анализ.")
			return
		}
	}
	if offset > count {
		writeError(w, 400, "invalid_query", "Неверный курсор.")
		return
	}
	var cursor any
	if next {
		raw, _ := json.Marshal(struct {
			Offset int    `json:"o"`
			Level  string `json:"l"`
			Query  string `json:"q"`
			Kind   string `json:"k"`
		}{offset + limit, level, query, kind})
		cursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	writeJSON(w, 200, map[string]any{"items": items, "next_cursor": cursor})
}
func (s *session) scan(f func(parser.Event) bool) error {
	file, e := os.Open(s.path)
	if e != nil {
		return e
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 32768), 8<<20)
	for scanner.Scan() {
		var v parser.Event
		if e = json.Unmarshal(scanner.Bytes(), &v); e != nil {
			return e
		}
		if !f(v) {
			break
		}
	}
	return scanner.Err()
}
func (s *session) detail(w http.ResponseWriter, id string) {
	found := false
	err := s.scan(func(ev parser.Event) bool {
		if ev.ID == id {
			found = true
			writeJSON(w, 200, ev)
			return false
		}
		return true
	})
	if err != nil {
		writeError(w, 500, "internal_error", "Не удалось прочитать анализ.")
		return
	}
	if !found {
		writeError(w, 404, "not_found", "Событие не найдено.")
	}
}

var errStorageLimit = errors.New("analysis storage limit exceeded")

type builder struct {
	file    *os.File
	written int64
	pending *parser.Event
	ops     []operation
	active  map[string]int
	hasJSON bool
}

func newBuilder() (*builder, error) {
	f, e := os.CreateTemp("", "terralyze-analysis-*.jsonl")
	if e != nil {
		return nil, e
	}
	return &builder{file: f, active: make(map[string]int)}, nil
}
func (b *builder) flush() error {
	if b.pending == nil {
		return nil
	}
	raw, e := json.Marshal(b.pending)
	if e != nil {
		return e
	}
	if b.written+int64(len(raw))+1 > 250_000_000 {
		return errStorageLimit
	}
	n, e := fmt.Fprintln(b.file, string(raw))
	b.written += int64(n)
	b.pending = nil
	return e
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
		b.pending.Timestamp == e.Timestamp && string(b.pending.JSON) == string(e.JSON) &&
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
