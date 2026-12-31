package web

import (
	"forge-runner-autoscale/internal/control"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthorizationAndReplay(t *testing.T) {
	e := control.Example(time.Now())
	e.Mode = "live"
	const origin = "https://app.example"
	s := New(e, origin, "operator")
	post := func(login, source string) int {
		r := httptest.NewRequest("POST", "/api", strings.NewReader(`{"Action":"stop","Revision":0}`))
		r.Header.Set("Tailscale-User-Login", login)
		r.Header.Set("Origin", source)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	require.Equal(t, 403, post("", origin))
	require.Equal(t, 403, post("other", origin))
	require.Equal(t, 403, post("operator", "https://other.example"))
	require.Equal(t, 200, post("operator", origin))
	require.Equal(t, 409, post("operator", origin))
}
