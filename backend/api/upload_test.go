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
			handler(testStore(t)).ServeHTTP(resp, req)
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

func TestUploadCapabilitiesAndSummaryMatchContract(t *testing.T) {
	h := handler(testStore(t))
	var result uploadResponse
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", "test.log")
	_, _ = part.Write([]byte("[ERROR] failed\n[WARN] retry\n[INFO] ok\n{\"type\":\"diagnostic\",\"@message\":\"bad\"}\n"))
	_ = form.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/analyze", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Summary["error"] != 1 || result.Summary["warning"] != 1 || result.Summary["info"] != 2 || !result.Capabilities["json"] || result.Capabilities["operations"] {
		t.Fatalf("response %+v", result)
	}
}
