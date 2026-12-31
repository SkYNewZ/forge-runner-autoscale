package driver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"
	"github.com/stretchr/testify/require"
)

const name1 = "fra-0123456789abcdef"

func testConfig() hetznerConfig {
	return hetznerConfig{Token: "t", Location: "fsn1", Owner: "home", Firewall: "runners", SSHKey: "ops", Image: "ubuntu-24.04", Types: []string{"cx22", "cax21"}}
}

type fake struct {
	t       *testing.T
	routes  map[string]string // "METHOD path" -> JSON body
	calls   []string
	created map[string]any
}

func fakeAPI(t *testing.T, routes map[string]string) (string, *fake) {
	f := &fake{t: t, routes: routes}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		f.calls = append(f.calls, key+"?"+r.URL.RawQuery)
		require.Equal(t, "Bearer t", r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			require.NoError(t, json.Unmarshal(b, &f.created))
		}
		w.Header().Set("Content-Type", "application/json")
		body, ok := routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"not found"}}`
		} else if strings.Contains(body, `"error"`) {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, f
}

func newFake(t *testing.T, routes map[string]string) (*hetzner, *fake) {
	url, f := fakeAPI(t, routes)
	return newHetzner(testConfig(), hcloud.WithEndpoint(url), hcloud.WithPollOpts(hcloud.PollOpts{})), f
}

func server(id int, name, owner string) string {
	return `{"id":` + itoa(id) + `,"name":"` + name + `","created":"2026-12-31T10:00:00Z","labels":{"forge-runner-autoscale/owner":"` + owner + `"},"server_type":{"name":"cx22"}}`
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func TestConfig(t *testing.T) {
	_, err := hetznerConfigFrom(func(string) string { return "" })
	require.ErrorContains(t, err, "HCLOUD_TOKEN, HETZNER_FIREWALL, HETZNER_LOCATION, HETZNER_OWNER, HETZNER_SERVER_TYPES, HETZNER_SSH_KEY")

	env := map[string]string{"HCLOUD_TOKEN": "t", "HETZNER_LOCATION": "fsn1", "HETZNER_OWNER": "home", "HETZNER_FIREWALL": "fw", "HETZNER_SSH_KEY": "k", "HETZNER_SERVER_TYPES": " cx22, ,cax21 "}
	cfg, err := hetznerConfigFrom(func(k string) string { return env[k] })
	require.NoError(t, err)
	require.Equal(t, []string{"cx22", "cax21"}, cfg.Types)
	require.Equal(t, "ubuntu-24.04", cfg.Image)

	env["HETZNER_OWNER"] = "a,b"
	_, err = hetznerConfigFrom(func(k string) string { return env[k] })
	require.ErrorContains(t, err, "HETZNER_OWNER")
}

func TestMicro(t *testing.T) {
	for in, want := range map[string]int64{"0.0095000000000000": 9500, "0.00000010": 1, "1": 1_000_000, "0": 0} {
		got, err := micro(in)
		require.NoError(t, err, in)
		require.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "abc", "-1"} {
		_, err := micro(in)
		require.Error(t, err, in)
	}
}

const pricing = `{"pricing":{"currency":"EUR",
 "primary_ips":[{"type":"ipv6","prices":[{"location":"fsn1","price_hourly":{"net":"0","gross":"0"}}]},
                {"type":"ipv4","prices":[{"location":"nbg1","price_hourly":{"net":"9","gross":"9"}},{"location":"fsn1","price_hourly":{"net":"0.0008","gross":"0.000952"}}]}],
 "server_types":[
  {"id":1,"name":"cx22","prices":[{"location":"nbg1","price_hourly":{"net":"9","gross":"9"}},{"location":"fsn1","price_hourly":{"net":"0.0060","gross":"0.007140"}}]},
  {"id":2,"name":"cax21","prices":[{"location":"hel1","price_hourly":{"net":"0.01","gross":"0.0119"}}]},
  {"id":3,"name":"ccx63","prices":[{"location":"fsn1","price_hourly":{"net":"1","gross":"1.19"}}]}]}}`

func TestPrices(t *testing.T) {
	h, _ := newFake(t, map[string]string{"GET /pricing": pricing})
	p, err := h.Prices(context.Background())
	require.NoError(t, err)
	// cax21 not sold in fsn1, ccx63 not allowed.
	require.Equal(t, map[string]int64{"cx22": 7140 + 952}, p)

	h, _ = newFake(t, map[string]string{"GET /pricing": strings.Replace(pricing, `"EUR"`, `"USD"`, 1)})
	_, err = h.Prices(context.Background())
	require.ErrorContains(t, err, "currency")
}

func TestList(t *testing.T) {
	h, f := newFake(t, map[string]string{"GET /servers": `{"servers":[` +
		server(1, name1, "home") + `,` + server(2, "fra-ffffffffffffffff", "other") + `,` + server(3, "web", "home") +
		`],"meta":{"pagination":{"page":1,"per_page":50,"next_page":null}}}`})
	ms, err := h.List(context.Background())
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, Machine{ID: "1", Name: name1, Type: "cx22", Created: ms[0].Created}, ms[0])
	require.Equal(t, 2026, ms[0].Created.Year())
	require.Contains(t, f.calls[0], "label_selector=forge-runner-autoscale%2Fowner%3D%3Dhome")
}

func TestCreate(t *testing.T) {
	h, f := newFake(t, map[string]string{
		"GET /firewalls": `{"firewalls":[{"id":7,"name":"runners"}]}`,
		"GET /ssh_keys":  `{"ssh_keys":[{"id":8,"name":"ops"}]}`,
		"POST /servers":  `{"server":` + server(42, name1, "home") + `,"action":{"id":1,"status":"running"},"next_actions":[]}`,
	})
	ctx := context.Background()
	for _, c := range []struct{ name, kind, ud, err string }{
		{"fra-xyz", "cx22", "#cloud-config", "name"},
		{name1, "ccx63", "#cloud-config", "not in HETZNER_SERVER_TYPES"},
		{name1, "cx22", "", "user data"},
		{name1, "cx22", strings.Repeat("a", maxUserData+1), "user data"},
	} {
		_, err := h.Create(ctx, c.name, c.kind, c.ud)
		require.ErrorContains(t, err, c.err)
	}
	require.Empty(t, f.calls)

	m, err := h.Create(ctx, name1, "cx22", "#cloud-config")
	require.NoError(t, err)
	require.Equal(t, "42", m.ID)
	require.Equal(t, map[string]any{
		"name": name1, "server_type": "cx22", "image": "ubuntu-24.04", "location": "fsn1",
		"ssh_keys": []any{float64(8)}, "firewalls": []any{map[string]any{"firewall": float64(7)}},
		"public_net": map[string]any{"enable_ipv4": true, "enable_ipv6": true},
		"user_data":  "#cloud-config", "start_after_create": true,
		"labels": map[string]any{ownerLabel: "home"},
	}, f.created)
}

func TestCreateMissingFirewall(t *testing.T) {
	h, f := newFake(t, map[string]string{"GET /firewalls": `{"firewalls":[]}`})
	_, err := h.Create(context.Background(), name1, "cx22", "#cloud-config")
	require.ErrorContains(t, err, "firewall")
	for _, c := range f.calls {
		require.NotContains(t, c, "POST")
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()
	m := Machine{ID: "1", Name: name1}

	h, f := newFake(t, map[string]string{
		"GET /servers/1":    `{"server":` + server(1, name1, "home") + `}`,
		"DELETE /servers/1": `{"action":{"id":2,"status":"running"}}`,
	})
	require.NoError(t, h.Delete(ctx, m))
	require.Equal(t, "DELETE /servers/1?", f.calls[1])

	for _, body := range []string{server(1, name1, "other"), server(1, "fra-ffffffffffffffff", "home"), server(1, "web", "home")} {
		h, f = newFake(t, map[string]string{"GET /servers/1": `{"server":` + body + `}`, "DELETE /servers/1": `{}`})
		require.ErrorContains(t, h.Delete(ctx, m), "refused")
		require.Len(t, f.calls, 1)
	}

	h, f = newFake(t, map[string]string{})
	require.NoError(t, h.Delete(ctx, m), "already gone")
	require.Len(t, f.calls, 1)

	require.ErrorContains(t, h.Delete(ctx, Machine{ID: "x", Name: name1}), "bad id")
}

func TestPermanentServerEvenWithOwnerLabel(t *testing.T) {
	for _, name := range []string{"permanent-linux", "fra-not-managed"} {
		h, f := newFake(t, map[string]string{"GET /servers/1": `{"server":` + server(1, name, "home") + `}`})
		require.ErrorContains(t, h.Delete(t.Context(), Machine{ID: "1", Name: name}), "refused")
		require.Len(t, f.calls, 1)
	}
}
