package parser

import (
	"encoding/json"
	"regexp"
	"strings"
)

var sensitiveKey = regexp.MustCompile(`(?i)password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie`)
var sensitiveAssignment = regexp.MustCompile(`(?i)(["']?[a-z0-9_.-]*(?:password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie)[a-z0-9_.-]*["']?\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'[^']*'|[^\s,;}]+)`)
var authorization = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]+`)

func redactText(value string) string {
	value = authorization.ReplaceAllString(value, "$1 [REDACTED]")
	return sensitiveAssignment.ReplaceAllString(value, "${1}[REDACTED]")
}

func redactValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		if sensitive, ok := typed["sensitive"].(bool); ok && sensitive {
			typed["value"] = "[REDACTED]"
		}
		for key, child := range typed {
			if sensitiveKey.MatchString(key) {
				typed[key] = "[REDACTED]"
			} else {
				typed[key] = redactValue(child)
			}
		}
		return typed
	case []any:
		for index, child := range typed {
			typed[index] = redactValue(child)
		}
		return typed
	case string:
		return redactText(typed)
	default:
		return value
	}
}

func redactEvent(event *Event) {
	originalJSON := string(event.JSON)
	messageIsJSON := event.Message == string(event.JSON) && len(event.JSON) > 0
	event.Resource = redactText(event.Resource)
	if len(event.JSON) == 0 {
		event.Message = redactText(event.Message)
		return
	}
	decoder := json.NewDecoder(strings.NewReader(string(event.JSON)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		event.JSON = nil
		event.Message = redactText(event.Message)
		return
	}
	safe, err := json.Marshal(redactValue(value))
	if err != nil {
		event.JSON = nil
		event.Message = redactText(event.Message)
		return
	}
	event.JSON = safe
	if messageIsJSON {
		event.Message = string(safe)
	} else if originalJSON != "" {
		event.Message = strings.ReplaceAll(event.Message, originalJSON, string(safe))
	}
	event.Message = redactText(event.Message)
}
