package parser

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactBeforeEmit(t *testing.T) {
	input := `{"type":"diagnostic","@message":"token=alpha","diagnostic":{"summary":"bad","password":"bravo"},"outputs":{"sensitive":true,"value":"charlie"}}
{"token":"delta",
-----BEGIN PRIVATE KEY-----
keycontents
-----END PRIVATE KEY-----
`
	err := Parse(strings.NewReader(input), func(event Event) error {
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"alpha", "bravo", "charlie", "delta", "keycontents"} {
			if strings.Contains(string(payload), secret) {
				t.Fatalf("unredacted secret in event %d", event.Line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
