package parser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxFileBytes = 100_000_000
	MaxLineBytes = 1 << 20
	MaxEvents    = 500_000
)

var (
	ErrFileTooLarge  = errors.New("log exceeds file size limit")
	ErrLineTooLong   = errors.New("log exceeds line size limit")
	ErrTooManyEvents = errors.New("log exceeds event count limit")
	ErrInvalidText   = errors.New("log is not UTF-8 text")
	ErrUnsupportedUI = errors.New("unsupported Terraform UI format major version")
)

type Event struct {
	ID           string          `json:"event_id"`
	Line         int             `json:"line_no"`
	LineEnd      int             `json:"line_end"`
	RepeatCount  int             `json:"repeat_count"`
	Severity     string          `json:"severity"`
	Message      string          `json:"message"`
	Timestamp    string          `json:"timestamp,omitempty"`
	Resource     string          `json:"resource,omitempty"`
	JSON         json.RawMessage `json:"json,omitempty"`
	ParseWarning string          `json:"parse_warning,omitempty"`
	OperationID  string          `json:"operation_id,omitempty"`
	Type         string          `json:"-"`
	Action       string          `json:"-"`
	Provisioner  string          `json:"-"`
}

func Parse(input io.Reader, emit func(Event) error) error {
	reader := &io.LimitedReader{R: input, N: MaxFileBytes + 1}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 32<<10), MaxLineBytes+3)
	scanner.Split(splitLine)
	count := 0
	inPrivateKey := false
	for lineNo := 1; scanner.Scan(); lineNo++ {
		if reader.N == 0 {
			return ErrFileTooLarge
		}
		line := scanner.Bytes()
		if lineNo == 1 {
			line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
		}
		if !utf8.Valid(line) || bytes.IndexByte(line, 0) >= 0 {
			return ErrInvalidText
		}
		text := string(line)
		if strings.IndexByte(text, 0x1b) >= 0 {
			text = ansi.ReplaceAllString(text, "")
		}
		text = strings.TrimSpace(text)
		if strings.Contains(text, "-----BEGIN ") && strings.Contains(text, "PRIVATE KEY-----") {
			inPrivateKey = true
		}
		endPrivateKey := strings.Contains(text, "-----END ") && strings.Contains(text, "PRIVATE KEY-----")
		if inPrivateKey {
			text = "[REDACTED]"
		}
		if endPrivateKey {
			inPrivateKey = false
		}
		event, err := parseLine(text, lineNo)
		if err != nil {
			return err
		}
		if event.Message == "" {
			continue
		}
		count++
		if count > MaxEvents {
			return ErrTooManyEvents
		}
		if err := emit(event); err != nil {
			return fmt.Errorf("emit event at line %d: %w", lineNo, err)
		}
	}
	if reader.N == 0 {
		return ErrFileTooLarge
	}
	return scanner.Err()
}

func splitLine(data []byte, atEOF bool) (int, []byte, error) {
	advance, line, err := bufio.ScanLines(data, atEOF)
	if len(line) > MaxLineBytes || (advance == 0 && len(data) > MaxLineBytes+1) {
		return 0, nil, ErrLineTooLong
	}
	return advance, line, err
}

var (
	arrayAssignment = regexp.MustCompile(`[:=]\s*(\[)\s*["{\[\]0-9tfn-]`)
	ansi            = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
	textTime        = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)\s+`)
	textLevel       = regexp.MustCompile(`(?i)^(?:\[(TRACE|DEBUG|INFO|WARN|WARNING|ERROR)\]\s*|(?:ERROR|WARNING|WARN|INFO):\s*)`)
	textResource    = regexp.MustCompile(`(?:^|\bwith\s+)((?:[\w-]+(?:\[(?:"(?:\\.|[^"\\])*"|\d+)\])?\.)+[\w-]+(?:\[(?:"(?:\\.|[^"\\])*"|\d+)\])?)(?:[:,]|\s*$)`)
	textOperation   = regexp.MustCompile(`(?i)^([^:]+):\s+(Creating|Modifying|Destroying|Reading|Creation complete|Modifications complete|Destruction complete|Read complete)\b`)
	hclBlockStart   = regexp.MustCompile(`(?i)^\s*[+~-]?\s*(?:resource|data)\s+"[^"]+"\s+"[^"]+"\s*\{\s*$`)
)

// Read UI metadata from the same redacted tree that is returned as JSON.
func field(record map[string]any, path ...string) string {
	for _, key := range path[:len(path)-1] {
		record, _ = record[key].(map[string]any)
	}
	value, _ := record[path[len(path)-1]].(string)
	return value
}

func parseLine(line string, number int) (Event, error) {
	event := Event{ID: strconv.Itoa(number), Line: number, LineEnd: number, RepeatCount: 1, Severity: "info", Message: line}
	if strings.HasPrefix(line, "{") {
		var record map[string]any
		decoder := json.NewDecoder(strings.NewReader(line))
		decoder.UseNumber()
		if err := decoder.Decode(&record); err != nil || strings.TrimSpace(line[decoder.InputOffset():]) != "" {
			event.ParseWarning = "Некорректная запись JSON"
			event.Message = "[REDACTED]"
			return event, nil
		}
		redactValue(record)
		event.Type = field(record, "type")
		if ui := field(record, "ui"); event.Type == "version" && ui != "" && strings.SplitN(ui, ".", 2)[0] != "1" {
			return Event{}, ErrUnsupportedUI
		}
		safe, err := json.Marshal(record)
		if err != nil {
			return Event{}, err
		}
		event.JSON = safe
		event.Action = field(record, "hook", "action")
		event.Provisioner = field(record, "hook", "provisioner")
		event.Message = first(field(record, "@message"), field(record, "diagnostic", "summary"), event.Type)
		if event.Message == "" {
			event.Message = string(safe)
		}
		event.Severity = severity(first(field(record, "diagnostic", "severity"), field(record, "@level")))
		event.Timestamp = timestamp(field(record, "@timestamp"))
		event.Resource = first(field(record, "diagnostic", "address"), field(record, "hook", "resource", "addr"), field(record, "change", "resource", "addr"))
		return event, nil
	}

	body := strings.TrimSpace(strings.TrimLeft(line, "│╷╵ "))
	if len(body) >= 20 && body[4] == '-' && body[10] == 'T' {
		if prefix := textTime.FindString(body); prefix != "" {
			event.Timestamp = timestamp(strings.TrimSpace(prefix))
			body = strings.TrimSpace(strings.TrimPrefix(body, prefix))
		}
	}
	if prefix := textLevel.FindString(body); prefix != "" {
		event.Severity = severity(strings.Trim(prefix, "[]: \t"))
	}
	if strings.Contains(body, ".") {
		if match := textResource.FindStringSubmatch(body); match != nil {
			event.Resource = match[1]
		}
	}
	if strings.Contains(body, ":") {
		if match := textOperation.FindStringSubmatch(body); match != nil {
			event.Resource = match[1]
			verb := strings.ToLower(match[2])
			event.Type = "apply_start"
			if strings.Contains(verb, "complete") {
				event.Type = "apply_complete"
			}
			switch {
			case strings.HasPrefix(verb, "creat"):
				event.Action = "create"
			case strings.HasPrefix(verb, "modif"):
				event.Action = "update"
			case strings.HasPrefix(verb, "destr"):
				event.Action = "delete"
			case strings.HasPrefix(verb, "read"):
				event.Action = "read"
			}
		}
	}
	event.Resource = redactText(event.Resource)
	if strings.HasSuffix(line, "{") && hclBlockStart.MatchString(line) {
		event.Message = redactText(line)
		return event, nil
	}
	index := strings.IndexByte(line, '{')
	// An assignment may hold an array of secrets before the first nested object.
	if strings.ContainsAny(line, ":=") {
		if match := arrayAssignment.FindStringSubmatchIndex(line); match != nil && (index < 0 || match[2] < index) {
			index = match[2]
		}
	}
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") && json.Valid([]byte(line)) {
		index = 0
	}
	if index >= 0 {
		dec := json.NewDecoder(strings.NewReader(line[index:]))
		dec.UseNumber()
		var value any
		prefix := line[:index]
		if err := dec.Decode(&value); err == nil {
			value = redactValue(value)
			if sensitivePrefix.MatchString(prefix) {
				value = "[REDACTED]"
			}
			safe, err := json.Marshal(value)
			if err != nil {
				return Event{}, err
			}
			event.JSON = safe
			tail := line[index+int(dec.InputOffset()):]
			if extra := strings.IndexAny(tail, "{["); extra >= 0 {
				tail = tail[:extra] + "[REDACTED]"
			}
			event.Message = redactText(prefix) + string(safe) + redactText(tail)
			return event, nil
		}
		event.ParseWarning = "Некорректный фрагмент JSON"
		event.Message = redactText(prefix) + "[REDACTED]"
	} else {
		event.Message = redactText(line)
	}
	return event, nil
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func severity(level string) string {
	switch strings.ToLower(level) {
	case "error":
		return "error"
	case "warn", "warning":
		return "warning"
	default:
		return "info"
	}
}

func timestamp(value string) string {
	if value == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-0700"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}
