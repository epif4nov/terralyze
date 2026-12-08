package parser

import (
	"errors"
	"strings"
	"testing"
)

func TestControlLog(t *testing.T) {
	input := "\x1b[31m│ Error: failed\x1b[0m\r\n" +
		"│   with module.app.example_instance.demo[\"blue\"],\n\n" +
		"2026-12-03T10:00:00.123+0500 [WARN] retry\n" +
		"{\"type\":\"version\",\"terraform\":\"1.1.0\",\"ui\":\"1.0\"}\n" +
		"{\"type\":\"planned_change\",\"change\":{\"resource\":{\"addr\":\"example_instance.plan\"}}}\n" +
		"{\"type\":\"apply_start\",\"@timestamp\":\"2026-12-03T05:00:02Z\",\"hook\":{\"resource\":{\"addr\":\"example_instance.apply\"}}}\n" +
		"{\"type\":\"diagnostic\",\"@level\":\"info\",\"diagnostic\":{\"severity\":\"error\",\"summary\":\"Quota exceeded\",\"address\":\"example_instance.apply\"}}\n" +
		"{\"type\":\n" +
		"{\"@level\":\"warn\",\"@message\":\"provider retry\"}"
	expected := []struct {
		line                       int
		level, timestamp, resource string
		json, warning              bool
	}{
		{1, "error", "", "", false, false},
		{2, "info", "", `module.app.example_instance.demo["blue"]`, false, false},
		{4, "warning", "2026-12-03T05:00:00.123Z", "", false, false},
		{5, "info", "", "", true, false},
		{6, "info", "", "example_instance.plan", true, false},
		{7, "info", "2026-12-03T05:00:02Z", "example_instance.apply", true, false},
		{8, "error", "", "example_instance.apply", true, false},
		{9, "info", "", "", false, true},
		{10, "warning", "", "", true, false},
	}
	i := 0
	err := Parse(strings.NewReader(input), func(event Event) error {
		if i >= len(expected) {
			t.Fatalf("unexpected event: %+v", event)
		}
		want := expected[i]
		if event.Line != want.line || event.LineEnd != want.line || event.RepeatCount != 1 ||
			event.Severity != want.level || event.Timestamp != want.timestamp || event.Resource != want.resource ||
			(event.JSON != nil) != want.json || (event.ParseWarning != "") != want.warning {
			t.Errorf("event %d: got %+v, want %+v", i, event, want)
		}
		if event.Line == 8 && event.Message != "Quota exceeded" {
			t.Errorf("diagnostic message: %q", event.Message)
		}
		i++
		return nil
	})
	if err != nil || i != len(expected) {
		t.Fatalf("got %d events and error %v", i, err)
	}
}

func TestLimitsAndUnsupportedVersion(t *testing.T) {
	emit := func(Event) error { return nil }
	for _, ending := range []string{"", "\n", "\r\n"} {
		if err := Parse(strings.NewReader(strings.Repeat("x", MaxLineBytes)+ending), emit); err != nil {
			t.Errorf("exact line limit with ending %q: %v", ending, err)
		}
		if err := Parse(strings.NewReader(strings.Repeat("x", MaxLineBytes+1)+ending), emit); !errors.Is(err, ErrLineTooLong) {
			t.Errorf("line above limit with ending %q: %v", ending, err)
		}
	}
	if err := Parse(strings.NewReader(`{"type":"version","ui":"2.0"}`), emit); !errors.Is(err, ErrUnsupportedUI) {
		t.Errorf("unsupported UI: %v", err)
	}
}

func TestHCLBlockStartIsNotMalformedJSON(t *testing.T) {
	line := `  + resource "terraform_data" "demo" {`
	err := Parse(strings.NewReader(line), func(event Event) error {
		if event.Message != strings.TrimSpace(line) || event.ParseWarning != "" || len(event.JSON) != 0 {
			t.Fatalf("HCL block was treated as JSON: %+v", event)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
