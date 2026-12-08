package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/epif4nov/terralyze/backend/parser"
)

func postLog(t *testing.T, h http.Handler, log string, expected int) string {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "fixture.log")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprint(part, log); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/analyze", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != expected {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if expected != 201 {
		return ""
	}
	var upload uploadResponse
	if err = json.Unmarshal(w.Body.Bytes(), &upload); err != nil {
		t.Fatal(err)
	}
	return "/api/analyses/" + upload.AnalysisID
}

type eventPage struct {
	Items []parser.Event `json:"items"`
	Next  string         `json:"next_cursor"`
	Prev  string         `json:"prev_cursor"`
	Page  int            `json:"page_number"`
}
type operationPage struct {
	Items  []operation `json:"items"`
	Next   string      `json:"next_cursor"`
	Bounds *timeBounds `json:"time_bounds"`
}

func request(t *testing.T, h http.Handler, method, path string, expected int, result any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	if w.Code != expected {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	if result != nil {
		if err := json.Unmarshal(w.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
}
func TestIndexIncludesGroupedLinesAndFilteredCursors(t *testing.T) {
	store := testStore(t)
	h := handler(store)
	base := postLog(t, h, "[WARN] Île\n[WARN] Île\n\n[WARN] Île\nX\nX\nY\n[WARN] Île", 201)
	var p eventPage
	request(t, h, "GET", base+"/events?around=8&limit=2", 200, &p)
	if p.Page != 3 || p.Prev == "" || p.Next != "" || len(p.Items) != 1 || p.Items[0].ID != "8" {
		t.Fatalf("anchored page %+v", p)
	}
	var prev eventPage
	request(t, h, "GET", base+"/events?limit=2&cursor="+p.Prev, 200, &prev)
	if len(prev.Items) != 2 || prev.Items[0].Line != 5 || prev.Items[0].LineEnd != 6 || prev.Items[0].RepeatCount != 2 {
		t.Fatalf("previous page %+v", prev)
	}
	path := base + "/events?query=%C3%AELE&level=warning&limit=1"
	for i, want := range []int{1, 4, 8} {
		var page eventPage
		request(t, h, "GET", path, 200, &page)
		if len(page.Items) != 1 || page.Items[0].Line != want || (i == 0 && page.Items[0].RepeatCount != 2) {
			t.Fatalf("filtered page %+v", page)
		}
		if i < 2 && page.Next == "" || i == 2 && page.Next != "" {
			t.Fatal("incorrect next cursor")
		}
		if page.Next != "" {
			request(t, h, "GET", base+"/events?cursor="+page.Next, 400, nil)
		}
		path = base + "/events?query=%C3%AELE&level=warning&limit=1&cursor=" + page.Next
	}
	request(t, h, "GET", base+"/events?around=8&query=y", 400, nil)
	request(t, h, "GET", base+"/events?around=3", 404, nil)
	request(t, h, "GET", base+"/events/2", 404, nil)
}
func TestTerraformCaptures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
	}{{"simple", 1}, {"complex", 3}} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile("../../testdata/terraform/" + tc.name + "/apply.log")
			if err != nil {
				t.Fatal(err)
			}
			h := handler(testStore(t))
			base := postLog(t, h, string(raw), 201)
			var bounds *timeBounds
			var seen = map[string]bool{}
			path := base + "/operations?limit=1"
			for i := 0; i < tc.count; i++ {
				var page operationPage
				request(t, h, "GET", path, 200, &page)
				if len(page.Items) != 1 {
					t.Fatal(page)
				}
				op := page.Items[0]
				if op.Status != "success" || len(op.Events) != 2 || seen[op.Resource] {
					t.Fatalf("correlation %+v", op)
				}
				seen[op.Resource] = true
				for _, id := range op.Events {
					var ev parser.Event
					request(t, h, "GET", base+"/events/"+id, 200, &ev)
					if ev.OperationID != op.ID || ev.Resource != op.Resource {
						t.Fatal(ev)
					}
				}
				if tc.name == "simple" {
					if op.Duration != nil || page.Bounds != nil {
						t.Fatal(page)
					}
				} else {
					if page.Bounds == nil || page.Bounds.End <= page.Bounds.Start || op.Duration == nil {
						t.Fatal(page)
					}
					if bounds != nil && *bounds != *page.Bounds {
						t.Fatal("time origin changed")
					}
					bounds = page.Bounds
				}
				if (page.Next != "") != (i+1 < tc.count) {
					t.Fatal("bad operation cursor")
				}
				path = base + "/operations?limit=1&cursor=" + page.Next
			}
			if tc.name == "complex" {
				var page eventPage
				request(t, h, "GET", base+"/events?query=Outputs", 200, &page)
				if len(page.Items) != 2 || !bytes.Contains(page.Items[1].JSON, []byte(`"ports":[8080,8081]`)) {
					t.Fatal("nested Terraform output missing")
				}
			}
		})
	}
}
func TestGlobalCapacityRollbackAndRelease(t *testing.T) {
	store := testStore(t)
	h := handler(store)
	base := postLog(t, h, "first", 201)
	used := store.used
	store.limit = used + 150
	postLog(t, h, "another\n"+strings.Repeat("x", 500), 503)
	if store.used != used {
		t.Fatal("failed upload leaked capacity")
	}
	files, err := os.ReadDir(store.dir)
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	request(t, h, "GET", base+"/events/1", 200, nil)
	request(t, h, "DELETE", base, 204, nil)
	request(t, h, "DELETE", base, 204, nil)
	if store.used != 0 {
		t.Fatal("delete did not reclaim capacity")
	}
	postLog(t, h, "first", 201)
}
func TestRecoveryRespectsOwnerAndUnrelatedFiles(t *testing.T) {
	store := testStore(t)
	f, err := store.createFiles()
	if err != nil {
		t.Fatal(err)
	}
	f.close()
	unrelated := filepath.Join(store.dir, "notes.jsonl")
	if err = os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if second, err := openStore(store.dir); err == nil {
		second.lock.Close()
		t.Fatal("live directory accepted a second owner")
	}
	if _, err = os.Stat(f.data.Name()); err != nil {
		t.Fatal("live file was removed")
	}
	store.lock.Close()
	next, err := openStore(store.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer next.lock.Close()
	for _, file := range []*os.File{f.data, f.search} {
		if _, err = os.Stat(file.Name()); !os.IsNotExist(err) {
			t.Fatal("orphan was not reclaimed")
		}
	}
	if raw, err := os.ReadFile(unrelated); err != nil || string(raw) != "keep" {
		t.Fatal("unrelated file changed")
	}
}
