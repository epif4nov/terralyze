package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Entries are ordered by source line. A final sentinel stores both file sizes.
type eventIndex struct {
	line, data, search int32
	level              byte
}

func levelCode(level string) byte {
	switch level {
	case "info":
		return 1
	case "warning":
		return 2
	case "error":
		return 3
	}
	return 0
}

type timeBounds struct {
	Start int64 `json:"start_ms"`
	End   int64 `json:"end_ms"`
}

func timelineBounds(ops []operation) *timeBounds {
	var bounds *timeBounds
	for _, op := range ops {
		if op.Duration == nil {
			continue
		}
		a, _ := time.Parse(time.RFC3339Nano, op.Start)
		z, _ := time.Parse(time.RFC3339Nano, op.End)
		if bounds == nil {
			bounds = &timeBounds{a.UnixMilli(), z.UnixMilli()}
		} else {
			bounds.Start = min(bounds.Start, a.UnixMilli())
			bounds.End = max(bounds.End, z.UnixMilli())
		}
	}
	return bounds
}

type pageCursor struct {
	Mode    string `json:"m,omitempty"`
	Exclude string `json:"x,omitempty"`
	Offset int    `json:"o"`
	Level  string `json:"l"`
	Query  string `json:"q"`
	Kind   string `json:"k"`
}

func (c pageCursor) at(n int) string {
	c.Offset = n
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}
func (c pageCursor) offset(raw string) (int, bool) {
	if raw == "" {
		return 0, true
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	var other pageCursor
	if err != nil || json.Unmarshal(b, &other) != nil || other.Offset < 0 {
		return 0, false
	}
	c.Offset = other.Offset
	return c.Offset, c == other
}
func (e *session) find(id string) (int, bool) {
	line, err := strconv.Atoi(id)
	if err != nil || line < 1 || strconv.Itoa(line) != id {
		return 0, false
	}
	n := len(e.entries) - 1
	i := sort.Search(n, func(i int) bool { return int(e.entries[i].line) >= line })
	return i, i < n && int(e.entries[i].line) == line
}
func (s *sessionStore) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	e := s.sessions[r.PathValue("id")]
	s.mu.RUnlock()
	if e == nil {
		writeError(w, 404, "not_found", "Анализ не найден.")
		return
	}
	if r.Method == http.MethodDelete {
		e.expire()
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(204)
		return
	}
	if !time.Now().Before(e.expires) {
		e.expire()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.gone {
		writeError(w, 410, "analysis_expired", "Срок анализа истёк.")
		return
	}
	missing := func() { writeError(w, 404, "not_found", "Событие не найдено.") }
	fail := func() { writeError(w, 500, "internal_error", "Не удалось прочитать анализ.") }
	invalid := func() {
		writeError(w, 400, "invalid_query", "Недопустимый параметр страницы.")
	}
	if id := r.PathValue("event"); id != "" {
		i, ok := e.find(id)
		if !ok {
			missing()
			return
		}
		file, err := os.Open(e.files.data.Name())
		if err != nil {
			fail()
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, e.record(file, i))
		return
	}
	params := r.URL.Query()
	kind := r.PathValue("kind")
	if kind != "events" && kind != "operations" {
		writeError(w, 404, "not_found", "Не найдено.")
		return
	}
	level := params.Get("level")
	query := strings.ToLower(params.Get("query"))
	around := params.Get("around")
	mode := params.Get("mode")
	exclude := strings.ToLower(params.Get("exclude"))
	if (mode != "" && mode != "all" && mode != "any") ||
		((mode != "" || exclude != "") && (kind != "events" || around != "")) ||
		(mode != "" && len(strings.Fields(query)) > 16) || len(exclude) > 1024 ||
		len(query) > 1024 || (level != "" && levelCode(level) == 0) || (kind == "operations" && (level != "" || query != "" || around != "")) || (around != "" && (level != "" || query != "" || params.Has("cursor"))) {
		invalid()
		return
	}
	limit := 100
	if params.Has("limit") {
		var err error
		limit, err = strconv.Atoi(params.Get("limit"))
		if err != nil || limit < 1 || limit > 500 {
			invalid()
			return
		}
	}
	cursor := pageCursor{Mode: mode, Exclude: exclude, Level: level, Query: query, Kind: kind}
	start, ok := cursor.offset(params.Get("cursor"))
	if !ok {
		invalid()
		return
	}
	if kind == "operations" {
		if start > len(e.ops) {
			invalid()
			return
		}
		end := min(start+limit, len(e.ops))
		var next any
		if end < len(e.ops) {
			next = cursor.at(end)
		}
		items := e.ops[start:end]
		if items == nil {
			items = []operation{}
		}
		writeJSON(w, 200, map[string]any{"items": items, "next_cursor": next, "time_bounds": e.bounds})
		return
	}
	if around != "" {
		i, ok := e.find(around)
		if !ok {
			missing()
			return
		}
		start = i / limit * limit
	}
	if start > len(e.entries)-1 {
		invalid()
		return
	}
	indices, next, err := e.matches(r.Context(), start, limit, levelCode(level), query, mode, exclude)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			fail()
		}
		return
	}
	file, err := os.Open(e.files.data.Name())
	if err != nil {
		fail()
		return
	}
	defer file.Close()
	var after, before any
	if next >= 0 {
		after = cursor.at(next)
	}
	meta := map[string]any{"next_cursor": after}
	if level == "" && query == "" && exclude == "" {
		if start > 0 {
			before = cursor.at(max(0, start-limit))
		}
		meta["prev_cursor"] = before
		meta["page_number"] = 1 + start/limit
	}
	// Stream indexed JSON records directly; a large page never needs to live in RAM.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	out := bufio.NewWriterSize(w, 32768)
	header, _ := json.Marshal(meta)
	out.Write(header[:len(header)-1])
	out.WriteString(`,"items":[`)
	var scratch [16384]byte
	for j, i := range indices {
		if j > 0 {
			out.WriteByte(',')
		}
		if _, err = io.CopyBuffer(out, e.record(file, i), scratch[:]); err != nil {
			return
		}
	}
	out.WriteString("]}")
	out.Flush()
}
func (e *session) record(f *os.File, i int) *io.SectionReader {
	a, b := e.entries[i].data, e.entries[i+1].data
	return io.NewSectionReader(f, int64(a), int64(b-a))
}

// The cursor points to the first unread match. Search reads normalized keys
// sequentially from that position; only returned records touch the JSON file.
func (e *session) matches(ctx context.Context, start, limit int, level byte, query, mode, exclude string) ([]int, int, error) {
	var in *bufio.Reader
	var buf []byte
	if query != "" || exclude != "" {
		f, err := os.Open(e.files.search.Name())
		if err != nil {
			return nil, -1, err
		}
		defer f.Close()
		if _, err = f.Seek(int64(e.entries[start].search), io.SeekStart); err != nil {
			return nil, -1, err
		}
		in = bufio.NewReaderSize(f, 64<<10)
	}
	hits := make([]int, 0, limit)
	needles := [][]byte{[]byte(query)}
	if mode != "" {
		needles = bytes.Fields([]byte(query))
	}
	blocked := []byte(exclude)
	for i := start; i < len(e.entries)-1; i++ {
		if i%128 == 0 && ctx.Err() != nil {
			return nil, -1, ctx.Err()
		}
		row := e.entries[i]
		if in != nil {
			size := int(e.entries[i+1].search - row.search)
			if cap(buf) < size {
				buf = make([]byte, size)
			}
			buf = buf[:size]
			if _, err := io.ReadFull(in, buf); err != nil {
				return nil, -1, err
			}
			if len(blocked) > 0 && bytes.Contains(buf, blocked) {
				continue
			}
			match := mode != "any" || len(needles) == 0
			for _, term := range needles {
				match = bytes.Contains(buf, term)
				if match == (mode == "any") {
					break
				}
			}
			if !match {
				continue
			}
		}
		if level != 0 && row.level != level {
			continue
		}
		if len(hits) == limit {
			return hits, i, nil
		}
		hits = append(hits, i)
	}
	return hits, -1, nil
}
