package driver

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPush(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("message") != "started" || r.PostFormValue("user") != "recipient" || r.PostFormValue("token") != "app" || r.PostFormValue("url") != "https://example.com" {
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"status":1}`))
	}))
	defer s.Close()
	require.NoError(t, Push(s.URL, "app", "recipient", "https://example.com", "started"))
	require.Error(t, Push(s.URL, "app", "", "", ""))
}
