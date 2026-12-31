package driver

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	upID     = "00798b85-efdc-41ca-8021-f6ef457b8531"
	upPlan   = "STARTER-4xCPU-16GB"
	upScript = "#!/bin/bash\necho secret\n"
)

func upServer(name, owner, state string) string {
	return `{"uuid":"` + upID + `","title":"` + name + `","plan":"` + upPlan + `","state":"` + state + `","created":1798700400,"labels":{"label":[{"key":"` + ownerLabel + `","value":"` + owner + `"}]}}`
}

func newUpFake(t *testing.T, routes map[string]string) (*upcloud, *fake) {
	url, f := fakeAPI(t, routes)
	return &upcloud{url, forgeClient(), upcloudConfig{Token: "t", Zone: "fi-hel1", Owner: "home", SSHKey: "ssh-ed25519 AAAA", Template: upcloudUbuntu, VAT: 20, Plans: []string{upPlan}}, map[string]Machine{}}, f
}

func TestUpCloudConfig(t *testing.T) {
	env := map[string]string{"UPCLOUD_TOKEN": "t", "UPCLOUD_ZONE": "fi-hel1", "UPCLOUD_OWNER": "home", "UPCLOUD_PLANS": " a, ,b ", "UPCLOUD_SSH_KEY": "ssh-ed25519 AAAA ops", "UPCLOUD_VAT_PERCENT": "20"}
	get := func(k string) string { return env[k] }
	cfg, err := upcloudConfigFrom(get)
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b"}, cfg.Plans)
	require.Equal(t, upcloudUbuntu, cfg.Template)
	for k, good := range env {
		env[k] = ""
		_, err = upcloudConfigFrom(get)
		require.ErrorContains(t, err, k)
		env[k] = good
	}
}

func TestUpCloudPrices(t *testing.T) {
	u, _ := newUpFake(t, map[string]string{"GET /price": `{"prices":{"zone":[
	 {"name":"de-fra1","server_plan_STARTER-4xCPU-16GB":{"amount":1,"price":9}},
	 {"name":"fi-hel1","server_plan_STARTER-4xCPU-16GB":{"amount":1,"price":4.1666},"server_plan_OTHER":{"amount":1,"price":1}}]}}`})
	p, err := u.Prices(t.Context())
	require.NoError(t, err)
	// 4.1666 net cents, plus 20 % VAT, rounded up.
	require.Equal(t, map[string]int64{upPlan: 50000}, p)
	u.cfg.Zone = "se-sto1"
	_, err = u.Prices(t.Context())
	require.ErrorContains(t, err, "none of")
}

func TestUpCloudListKeepsOnlyOwnedMachines(t *testing.T) {
	u, f := newUpFake(t, map[string]string{
		"GET /server":         `{"servers":{"server":[` + upServer(name1, "home", "started") + `,` + upServer(name1, "other", "started") + `,` + upServer("web", "home", "started") + `]}}`,
		"GET /server/" + upID: `{"server":` + upServer(name1, "home", "started") + `}`,
	})
	ms, err := u.List(t.Context())
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, upID, ms[0].ID)
	require.Equal(t, upPlan, ms[0].Type)
	require.EqualValues(t, 1798700400, ms[0].Created.Unix())
	require.Contains(t, f.calls[0], "label=forge-runner-autoscale%2Fowner%3Dhome")
	again, err := u.List(t.Context())
	require.NoError(t, err)
	require.Equal(t, ms, again)
	require.Len(t, f.calls, 3, "the detail of a known server is not read again")

	u, _ = newUpFake(t, map[string]string{"GET /server": `{}`})
	_, err = u.List(t.Context())
	require.Error(t, err, "a malformed answer is not an empty list")
}

func TestUpCloudCreate(t *testing.T) {
	plans := `{"plans":{"plan":[{"name":"` + upPlan + `","storage_size":50,"storage_tier":"standard"}]}}`
	u, f := newUpFake(t, map[string]string{"GET /plan": plans, "POST /server": `{"server":` + upServer(name1, "home", "maintenance") + `}`})
	for _, c := range []struct{ name, plan, script string }{
		{"web", upPlan, upScript}, {name1, "OTHER", upScript}, {name1, upPlan, "#cloud-config"}, {name1, upPlan, upScript + strings.Repeat("a", maxUserData)},
	} {
		_, err := u.Create(t.Context(), c.name, c.plan, c.script)
		require.Error(t, err)
	}
	require.Empty(t, f.calls)

	m, err := u.Create(t.Context(), name1, upPlan, upScript)
	require.NoError(t, err)
	require.Equal(t, upID, m.ID)
	s := f.created["server"].(map[string]any)
	require.Equal(t, "yes", s["metadata"], "cloud-init reads the user data from the metadata service")
	require.Equal(t, map[string]any{"storage_device": []any{map[string]any{"action": "clone", "storage": upcloudUbuntu, "title": name1, "size": float64(50), "tier": "standard"}}}, s["storage_devices"])
	script := s["user_data"].(string)
	require.Less(t, strings.Index(script, "--ctstate NEW -j DROP"), strings.Index(script, "echo secret"), "inbound traffic is closed before the runner starts")
	check := exec.Command("bash", "-n")
	check.Stdin = strings.NewReader(script)
	out, err := check.CombinedOutput()
	require.NoError(t, err, string(out))

	u, _ = newUpFake(t, map[string]string{"GET /plan": plans, "POST /server": `{"error":{"error_code":"SERVER_CORE_LIMIT_REACHED","error_message":"echo secret"}}`})
	_, err = u.Create(t.Context(), name1, upPlan, upScript)
	require.ErrorContains(t, err, "SERVER_CORE_LIMIT_REACHED")
	require.NotContains(t, err.Error(), "secret")
}

func TestUpCloudDelete(t *testing.T) {
	m := Machine{ID: upID, Name: name1}
	path := "/server/" + upID
	for state, last := range map[string]string{"started": "POST " + path + "/stop?", "maintenance": "GET " + path + "?", "stopped": "DELETE " + path + "?storages=1&backups=delete"} {
		u, f := newUpFake(t, map[string]string{"GET " + path: `{"server":` + upServer(name1, "home", state) + `}`, "POST " + path + "/stop": `{}`, "DELETE " + path: ""})
		require.NoError(t, u.Delete(t.Context(), m), state)
		require.Equal(t, last, f.calls[len(f.calls)-1])
	}
	for _, s := range []string{upServer(name1, "other", "stopped"), upServer("web", "home", "stopped"), upServer("fra-ffffffffffffffff", "home", "stopped")} {
		u, f := newUpFake(t, map[string]string{"GET " + path: `{"server":` + s + `}`})
		require.ErrorContains(t, u.Delete(t.Context(), m), "refused")
		require.Len(t, f.calls, 1)
	}
	u, _ := newUpFake(t, nil)
	require.NoError(t, u.Delete(t.Context(), m), "already gone")
	require.ErrorContains(t, u.Delete(t.Context(), Machine{ID: "../account", Name: name1}), "bad id")
}
