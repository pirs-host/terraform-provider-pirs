package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMissingInventory(t *testing.T) {
	for _, body := range []string{`{}`, `{"servers":null}`, `{"servers":[{}]}`, `{"servers":[{"id":"a"},{"id":"a"}]}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		_, err := New(s.URL, "", "test").ListServers(t.Context())
		s.Close()
		if err == nil {
			t.Errorf("accepted invalid response %s", body)
		}
	}
}
