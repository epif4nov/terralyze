package parser

import (
	"regexp"
	"strings"
)

const secretName = `password|passwd|secret|token|authorization|api[_-]?key|private[_-]?key|access[_-]?key|credential|cookie`
const assignmentPrefix = `(?i)(["']?[a-z0-9_.-]*(?:` + secretName + `)[a-z0-9_.-]*["']?\s*[:=]\s*)`

var sensitiveKey = regexp.MustCompile(`(?i)` + secretName)
var sensitiveAssignment = regexp.MustCompile(assignmentPrefix + `(?:"(?:\\.|[^"\\])*(?:"|$)|'(?:\\.|[^'\\])*(?:'|$)|[^\s,;}]+)`)
var sensitivePrefix = regexp.MustCompile(assignmentPrefix + `$`)
var authorization = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[a-z0-9._~+/=-]+`)
var credentialURI = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^:/@\s]+:)[^@/\s]+(@)`)

var cookieHeader = regexp.MustCompile(`(?i)\b((?:set-)?cookie\s*[:=]\s*)[^\r\n]*`)

func redactText(value string) string {
	if strings.ContainsAny(value, "cC") {
		value = cookieHeader.ReplaceAllString(value, "${1}[REDACTED]")
	}
	if strings.ContainsAny(value, "bB") {
		value = authorization.ReplaceAllString(value, "$1 [REDACTED]")
	}
	value = credentialURI.ReplaceAllString(value, "${1}[REDACTED]${2}")
	if !strings.ContainsAny(value, ":=") || !sensitiveKey.MatchString(value) {
		return value
	}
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
