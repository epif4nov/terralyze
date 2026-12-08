package parser

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNestedRedactionAndPrecision(t *testing.T) {
	input := `{"@message":"safe label","hook":{"action":"token=insideAction","resource":{"addr":"password=insideAddr"}},"data":[{"nested":[{"sensitive":true,"value":{"a":"insideValue"}},{"\u0074oken":"insideKey"}]}],"integer":9007199254740993}
[WARN] provider response {"data":[{"password":"insideField"}],"ok":true} trailing
password={"a":"insideContainer"}
{"broken":{"sensitive":true,"value":"insideBroken"}
Authorization: Bearer insideHeader
[{"sensitive":true,"value":"insideArray"}]
[INFO] password=[{"foo":"insideObject"}]
`
	n := 0
	err := Parse(strings.NewReader(input), func(e Event) error {
		n++
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "inside") || strings.Contains(e.Action, "inside") {
			t.Fatalf("masking failed at line %d", n)
		}
		switch n {
		case 1:
			if !strings.Contains(string(e.JSON), "9007199254740993") || e.Message != "safe label" {
				t.Fatal(e)
			}
		case 2:
			if e.Severity != "warning" || !strings.Contains(e.Message, "trailing") || !json.Valid(e.JSON) {
				t.Fatal(e)
			}
		case 4:
			if e.ParseWarning == "" {
				t.Fatal("missing malformed-JSON warning")
			}
		case 6:
			if !json.Valid(e.JSON) {
				t.Fatal(e)
			}
		}
		return nil
	})
	if err != nil || n != 7 {
		t.Fatalf("events=%d err=%v", n, err)
	}
}
