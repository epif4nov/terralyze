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
		text := strings.TrimSpace(ansi.ReplaceAllString(string(line), ""))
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
		redactEvent(&event)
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
	ansi          = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
	textTime      = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)\s+`)
	textLevel     = regexp.MustCompile(`(?i)^(?:\[(TRACE|DEBUG|INFO|WARN|WARNING|ERROR)\]\s*|(?:ERROR|WARNING|WARN|INFO):\s*)`)
	textResource  = regexp.MustCompile(`(?:^|\bwith\s+)((?:[\w-]+(?:\[(?:"(?:\\.|[^"\\])*"|\d+)\])?\.)+[\w-]+(?:\[(?:"(?:\\.|[^"\\])*"|\d+)\])?)(?:[:,]|\s*$)`)
	textOperation = regexp.MustCompile(`(?i)^([^:]+):\s+(Creating|Modifying|Destroying|Reading|Creation complete|Modifications complete|Destruction complete|Read complete)\b`)
)

type resourceAddress struct {
	Address string `json:"addr"`
}

type uiRecord struct {
	Level     string `json:"@level"`
	Message   string `json:"@message"`
	Timestamp string `json:"@timestamp"`
	Type      string `json:"type"`
	UI        string `json:"ui"`
	Hook      struct {
		Resource    resourceAddress `json:"resource"`
		Action      string          `json:"action"`
		Provisioner string          `json:"provisioner"`
	} `json:"hook"`
	Change struct {
		Resource resourceAddress `json:"resource"`
	} `json:"change"`
	Diagnostic struct {
		Severity string `json:"severity"`
		Summary  string `json:"summary"`
		Address  string `json:"address"`
	} `json:"diagnostic"`
}

func parseLine(line string, number int) (Event, error) {
	event := Event{ID: strconv.Itoa(number), Line: number, LineEnd: number, RepeatCount: 1, Severity: "info", Message: line}
	if strings.HasPrefix(line, "{") {
		var record uiRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			event.ParseWarning = "Некорректная запись JSON"
			return event, nil
		}
		if record.Type == "version" && record.UI != "" && strings.SplitN(record.UI, ".", 2)[0] != "1" {
			return Event{}, ErrUnsupportedUI
		}
		event.JSON = json.RawMessage(line)
		event.Type = record.Type
		event.Action = record.Hook.Action
		event.Provisioner = record.Hook.Provisioner
		event.Message = first(record.Message, record.Diagnostic.Summary, record.Type, line)
		event.Severity = severity(first(record.Diagnostic.Severity, record.Level))
		event.Timestamp = timestamp(record.Timestamp)
		event.Resource = first(record.Diagnostic.Address, record.Hook.Resource.Address, record.Change.Resource.Address)
		return event, nil
	}

	body := strings.TrimSpace(strings.TrimLeft(line, "│╷╵ "))
	if prefix := textTime.FindString(body); prefix != "" {
		event.Timestamp = timestamp(strings.TrimSpace(prefix))
		body = strings.TrimSpace(strings.TrimPrefix(body, prefix))
	}
	if prefix := textLevel.FindString(body); prefix != "" {
		event.Severity = severity(strings.Trim(prefix, "[]: \t"))
	}
	if match := textResource.FindStringSubmatch(body); match != nil {
		event.Resource = match[1]
	}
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
	if index := strings.IndexByte(body, '{'); index >= 0 {
		var value json.RawMessage
		if err := json.NewDecoder(strings.NewReader(body[index:])).Decode(&value); err == nil {
			event.JSON = value
		} else {
			event.ParseWarning = "Некорректный фрагмент JSON"
		}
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
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999-0700"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano)
		}
	}
	return ""
}
