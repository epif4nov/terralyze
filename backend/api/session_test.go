package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSessionLifecycle(t *testing.T) {
	h := handler(testStore(t))
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("file", "example.log")
	fmt.Fprint(part, `{"type":"apply_start","@timestamp":"2026-01-01T10:00:00Z","hook":{"resource":{"addr":"demo.example"},"action":"create"}}
{"type":"diagnostic","@level":"error","@message":"token=private-value"}
{"type":"apply_complete","@timestamp":"2026-01-01T10:00:02Z","hook":{"resource":{"addr":"demo.example"},"action":"create"}}
`)
	form.Close()
	req := httptest.NewRequest("POST", "/api/analyze", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatalf("upload %d %s", w.Code, w.Body.String())
	}
	var result uploadResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(method, path, nil))
		return r
	}
	base := "/api/analyses/" + result.AnalysisID
	page := call("GET", base+"/events?limit=1")
	if page.Code != 200 {
		t.Fatal(page.Body.String())
	}
	var p struct {
		Items []json.RawMessage `json:"items"`
		Next  string            `json:"next_cursor"`
	}
	if err := json.Unmarshal(page.Body.Bytes(), &p); err != nil || len(p.Items) != 1 || p.Next == "" {
		t.Fatalf("page %s %v", page.Body.String(), err)
	}
	second := call("GET", base+"/events?limit=1&cursor="+p.Next)
	if second.Code != 200 || strings.Contains(second.Body.String(), "private-value") {
		t.Fatalf("second %d %s", second.Code, second.Body.String())
	}
	if got := call("GET", base+"/events?level=error&query=token"); got.Code != 200 || strings.Contains(got.Body.String(), "private-value") {
		t.Fatalf("filter %d %s", got.Code, got.Body.String())
	}
	if got := call("GET", base+"/events/2"); got.Code != 200 || strings.Contains(got.Body.String(), "private-value") {
		t.Fatalf("detail %d %s", got.Code, got.Body.String())
	}
	if got := call("GET", base+"/operations"); got.Code != 200 || !strings.Contains(got.Body.String(), "2000") {
		t.Fatalf("operations %d %s", got.Code, got.Body.String())
	}
	var workers sync.WaitGroup
	for i := 0; i < 10; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if got := call("GET", base+"/events"); got.Code != 200 {
				t.Errorf("concurrent read status %d", got.Code)
			}
		}()
	}
	workers.Wait()
	if got := call("DELETE", base); got.Code != 204 {
		t.Fatal(got.Code)
	}
	if got := call("DELETE", base); got.Code != 204 {
		t.Fatal(got.Code)
	}
	if got := call("GET", base+"/events"); got.Code != 410 {
		t.Fatal(got.Code)
	}
}
func TestExpiredSessionDeletesFile(t *testing.T) {
	store := testStore(t)
	files, err := store.createFiles()
	if err != nil {
		t.Fatal(err)
	}
	path := files.data.Name()
	files.close()
	store.put("test", &session{expires: time.Now().Add(20 * time.Millisecond), files: files})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expired file still exists")
}

func testStore(t *testing.T) *sessionStore {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.lock.Close() })
	return s
}
