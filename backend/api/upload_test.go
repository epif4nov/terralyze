package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUpload(t *testing.T) {
	tests := []struct {
		name, filename, content string
		status                  int
		code                    string
	}{
		{"valid", "log.txt", "Error: failed\n[WARN] retry\n", http.StatusCreated, ""},
		{"empty", "log.txt", "", http.StatusBadRequest, "invalid_input"},
		{"extension", "log.csv", "test", http.StatusUnsupportedMediaType, "unsupported_format"},
		{"invalid utf8", "log.txt", string([]byte{0xff}), http.StatusUnsupportedMediaType, "unsupported_format"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, err := form.CreateFormFile("file", tt.filename)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write([]byte(tt.content)); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/analyze", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			resp := httptest.NewRecorder()
			NewHandler().ServeHTTP(resp, req)
			if resp.Code != tt.status {
				t.Fatalf("status = %d, want %d", resp.Code, tt.status)
			}
			if got := resp.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control = %q", got)
			}
			if tt.code != "" {
				var value errorResponse
				if err := json.Unmarshal(resp.Body.Bytes(), &value); err != nil {
					t.Fatal(err)
				}
				if value.Code != tt.code {
					t.Fatalf("code = %q, want %q", value.Code, tt.code)
				}
			} else {
				var value uploadResponse
				if err := json.Unmarshal(resp.Body.Bytes(), &value); err != nil {
					t.Fatal(err)
				}
				if value.Summary["error"] != 1 || value.Summary["warning"] != 1 {
					t.Fatalf("summary = %v", value.Summary)
				}
			}
		})
	}
}
