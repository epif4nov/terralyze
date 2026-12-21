package api

import (
	"bytes"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestKT2Filters(t *testing.T) {
	h := handler(testStore(t))
	base := postLog(t, h, "[ERROR] vm prod\n[ERROR] prod in VM\n[WARN] vm test\n[ERROR] disk prod\n", 201) + "/events?"
	for _, tc := range []struct{ query, ids string }{
		{"query=vm+prod", "1"},
		{"query=vm+prod&mode=all", "12"},
		{"query=vm+disk&mode=any&exclude=TEST", "124"},
		{"exclude=prod", "3"},
		{"query=vm&level=warning", "3"},
	} {
		var page eventPage
		request(t, h, "GET", base+tc.query, 200, &page)
		got := ""
		for _, item := range page.Items {
			got += item.ID
		}
		if got != tc.ids {
			t.Errorf("%s: got %s, want %s", tc.query, got, tc.ids)
		}
	}
	var one, two eventPage
	path := base + "query=vm+prod&mode=all&limit=1"
	request(t, h, "GET", path, 200, &one)
	if one.Next == "" {
		t.Fatal("missing cursor")
	}
	request(t, h, "GET", path+"&cursor="+one.Next, 200, &two)
	if len(two.Items) != 1 || two.Items[0].ID != "2" || two.Next != "" {
		t.Fatal("pagination")
	}
	request(t, h, "GET", path+"&exclude=vm&cursor="+one.Next, 400, nil)
	request(t, h, "GET", base+"mode=bad", 400, nil)
	request(t, h, "GET", base+"mode=all&query="+strings.Repeat("x+", 17), 400, nil)
}

func TestKT2RedactionAcrossSession(t *testing.T) {
	store := testStore(t)
	h := handler(store)
	base := postLog(t, h, `{"@message":"safeMarker","nested":[{"token":"FAKE_A"},{"sensitive":true,"value":"FAKE_B"}],"hook":{"resource":{"addr":"https://demo:FAKE_C@host"}}}
Cookie: sid=FAKE_D; csrf=FAKE_E
`, 201)
	for _, suffix := range []string{"/events", "/events/1", "/events/2", "/operations"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", base+suffix, nil))
		if w.Code != 200 || bytes.Contains(bytes.ToLower(w.Body.Bytes()), []byte("fake_")) {
			t.Fatal("unsafe or unavailable response", suffix)
		}
	}
	var page eventPage
	request(t, h, "GET", base+"/events?query=safemarker", 200, &page)
	if len(page.Items) != 1 {
		t.Fatal("lost safe marker")
	}
	store.mu.RLock()
	e := store.sessions[strings.TrimPrefix(base, "/api/analyses/")]
	store.mu.RUnlock()
	for _, name := range []string{e.files.data.Name(), e.files.search.Name()} {
		data, err := os.ReadFile(name)
		if err != nil || len(data) == 0 || bytes.Contains(bytes.ToLower(data), []byte("fake_")) {
			t.Fatal("session file check failed")
		}
	}
	request(t, h, "DELETE", base, 204, nil)
}
