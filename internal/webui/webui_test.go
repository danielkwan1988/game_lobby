package webui

import (
	"net/http/httptest"
	"testing"
)

func TestHTMLAlwaysRevalidatesIncludingHomepage(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"/", "/friends", "/messages"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("%s: %d %s", url, w.Code, w.Header().Get("Cache-Control"))
		}
	}
}
