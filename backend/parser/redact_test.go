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

func TestEnvironmentCredentialRedaction(t *testing.T) {
	input := `TF_VAR_password="insideTerraformValue"
AWS_ACCESS_KEY_ID=insideAccessKey
AWS_SECRET_ACCESS_KEY=insideSecretKey
Authorization: Bearer insideBearer
{"outputs":{"db":{"sensitive":true,"value":"insideOutput"}}}
`
	err := Parse(strings.NewReader(input), func(event Event) error {
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), "inside") {
			t.Fatalf("credential in event %d: %s", event.Line, payload)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCredentialURIAndCookieRedaction(t *testing.T) {
	input := "password=TestPassword123\ntoken=TestToken123456\nAuthorization: Bearer FakeToken123456\napi_key=FakeApiKey123456\nhttps://admin:FakePassword123@example.com\nCookie: session=FakeSession123\npostgres://admin:FakePassword123@localhost:5432/db\n"
	count := 0
	err := Parse(strings.NewReader(input), func(event Event) error {
		count++
		payload, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"TestPassword123", "TestToken123456", "FakeToken123456", "FakeApiKey123456", "FakePassword123", "FakeSession123"} {
			if strings.Contains(string(payload), secret) {
				t.Fatalf("credential in event %d", event.Line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 7 {
		t.Fatalf("checked %d lines, want 7", count)
	}
}
