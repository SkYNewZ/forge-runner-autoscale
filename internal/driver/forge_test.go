package driver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type seen struct{ method, path, auth, body string }

// fakeForge answers each "METHOD /path" with the given status and body and records every request.
func fakeForge(t *testing.T, routes map[string]string) (*forge, *[]seen) {
	t.Helper()
	var got []seen
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), string(b)})
		answer, ok := routes[r.Method+" "+r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		status, body, _ := strings.Cut(answer, " ")
		w.WriteHeader(map[string]int{"200": 200, "204": 204, "403": 403, "302": 302, "401": 401, "404": 404, "500": 500}[status])
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	f, err := loadForge(testEnv(t, strings.TrimPrefix(srv.URL, "https://")))
	if err != nil {
		t.Fatal(err)
	}
	f.client.Transport = srv.Client().Transport
	return f, &got
}

func testEnv(t *testing.T, host string) func(string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bootstrap.sh")
	if err := os.WriteFile(path, []byte("echo @NAME@ @HOST@ \"$1\"; read a; read b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"FORGE_HOST": host, "FORGE_TOKEN": "secret-token",
		"FORGE_REGISTRY_HOST": "registry.example.ts.net", "FORGE_BOOTSTRAP_FILE": path,
	}
	return func(k string) string { return env[k] }
}

func TestLoadForgeFailsClosed(t *testing.T) {
	for _, key := range []string{"FORGE_HOST", "FORGE_TOKEN", "FORGE_REGISTRY_HOST", "FORGE_BOOTSTRAP_FILE"} {
		good := testEnv(t, "git.example.ts.net")
		if _, err := loadForge(func(k string) string {
			if k == key {
				return ""
			}
			return good(k)
		}); err == nil {
			t.Errorf("empty %s accepted", key)
		}
	}
	env := testEnv(t, "git.example.ts.net")
	os.Chmod(env("FORGE_BOOTSTRAP_FILE"), 0o666)
	if _, err := loadForge(env); err == nil {
		t.Error("world-writable bootstrap accepted")
	}
	if _, err := loadForge(func(k string) string {
		if k == "FORGE_HOST" {
			return "evil.example/x"
		}
		return env(k)
	}); err == nil {
		t.Error("host with a path accepted")
	}
}

func TestQueue(t *testing.T) {
	f, got := fakeForge(t, map[string]string{"GET /_runner/automation/queue": `200 {"jobs":3,"oldestSeconds":120}`})
	q, err := f.Queue(context.Background())
	if err != nil || q != (Queue{Count: 3, OldestSeconds: 120}) {
		t.Fatalf("queue %+v %v", q, err)
	}
	if (*got)[0].auth != "Bearer secret-token" {
		t.Errorf("auth %q", (*got)[0].auth)
	}
	empty, _ := fakeForge(t, map[string]string{"GET /_runner/automation/queue": `200 {"jobs":0,"oldestSeconds":null}`})
	if got, err := empty.Queue(t.Context()); err != nil || got != (Queue{}) {
		t.Fatal(got, err)
	}
	for _, body := range []string{`200 {"jobs":3,"oldestSeconds":null}`, `200 {"jobs":0}`, `200 {"count":3,"oldestSeconds":90}`, `200 {"jobs":3}`, `200 {"jobs":-1,"oldestSeconds":0}`, `200 nope`, `500 {}`, `302 {}`} {
		f, _ := fakeForge(t, map[string]string{"GET /_runner/automation/queue": body})
		if _, err := f.Queue(context.Background()); err == nil {
			t.Errorf("%s accepted", body)
		}
	}
}

func TestQueueStats(t *testing.T) {
	const day = `"running":1,"last24Hours":{"completed":3,"waitSeconds":{"median":20,"max":300},"runSeconds":{"median":100,"p90":900}}`
	const empty = `"running":0,"last24Hours":{"completed":0,"waitSeconds":{"median":null,"max":null},"runSeconds":{"median":null,"p90":null}}`
	const mac = `"os":"macos","jobs":2,"oldestSeconds":600,` + day
	const linux = `"os":"linux","jobs":1,"oldestSeconds":30,` + day
	read := func(body string) (Queue, error) {
		f, _ := fakeForge(t, map[string]string{"GET /_runner/automation/queue": "200 " + body})
		return f.Queue(t.Context())
	}
	q, err := read(`{"jobs":3,"oldestSeconds":600,` + day + `,"byOs":[{` + linux + `},{` + mac + `}],"byLabels":[{"labels":["arm64","macos"],` + mac + `},{"labels":["ubuntu-latest"],` + linux + `}]}`)
	require.NoError(t, err)
	require.Equal(t, 1, q.Count)
	require.Equal(t, 30, q.OldestSeconds)
	s := q.Stats
	require.Equal(t, 3, *s.Jobs)
	require.Equal(t, 1, s.Running)
	require.Equal(t, 3, s.Last24Hours.Completed)
	require.Equal(t, 20, *s.Last24Hours.WaitSeconds.Median)
	require.Equal(t, 300, *s.Last24Hours.WaitSeconds.Max)
	require.Equal(t, 100, *s.Last24Hours.RunSeconds.Median)
	require.Equal(t, 900, *s.Last24Hours.RunSeconds.P90)
	require.Equal(t, []string{"arm64", "macos"}, s.ByLabels[0].Labels)

	q, err = read(`{"jobs":2,"oldestSeconds":600,` + day + `,"byOs":[{` + mac + `}],"byLabels":[{"labels":["macos"],` + mac + `}]}`)
	require.NoError(t, err)
	require.Zero(t, q.Count, "a macOS queue must not start a Linux server")

	q, err = read(`{"jobs":0,"oldestSeconds":null,` + empty + `,"byOs":[],"byLabels":[]}`)
	require.NoError(t, err)
	require.Zero(t, q.Count)
	require.Nil(t, q.Stats.Last24Hours.WaitSeconds.Median)

	for name, body := range map[string]string{
		"lost group":        `{"jobs":3,"oldestSeconds":600,` + day + `,"byOs":[{` + mac + `}],"byLabels":[{"labels":["macos"],` + mac + `}]}`,
		"no groups":         `{"jobs":3,"oldestSeconds":600,` + day + `}`,
		"group without age": `{"jobs":1,"oldestSeconds":30,` + day + `,"byOs":[{"os":"linux","jobs":1,"oldestSeconds":null,` + day + `}],"byLabels":[{"labels":["linux"],` + linux + `}]}`,
		"group without day": `{"jobs":1,"oldestSeconds":30,` + day + `,"byOs":[{"os":"linux","jobs":1,"oldestSeconds":30}],"byLabels":[{"labels":["linux"],` + linux + `}]}`,
	} {
		_, err := read(body)
		require.Error(t, err, name)
	}
}

func TestRunners(t *testing.T) {
	f, _ := fakeForge(t, map[string]string{"GET /_runner/automation/runners": `200 {"runners":[{"id":7,"name":"r","state":"idle","maintenance":true}],"periods":[]}`})
	rs, err := f.Runners(context.Background())
	if err != nil || len(rs) != 1 || rs[0] != (Runner{7, "r", "idle", true}) {
		t.Fatalf("runners %+v %v", rs, err)
	}
	for _, body := range []string{`200 {}`, `200 {"runners":[{"id":0,"name":"r","state":"idle"}]}`} {
		f, _ := fakeForge(t, map[string]string{"GET /_runner/automation/runners": body})
		if _, err := f.Runners(context.Background()); err == nil {
			t.Errorf("%s accepted", body)
		}
	}
}

const command = `curl -fsSL https://x/bootstrap.sh -o /tmp/b; printf '%s\n' 'tskey-auth-abc123' 'reg-TOKEN_9' | bash /tmp/b; rm -rf /`

func TestUserData(t *testing.T) {
	answer, _ := json.Marshal(map[string]any{"command": command})
	f, got := fakeForge(t, map[string]string{"POST /_runner/automation/invitations": "200 " + string(answer)})
	data, err := f.UserData(context.Background(), "fra-1234567890abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if (*got)[0].body != `{"name":"fra-1234567890abcdef"}` {
		t.Errorf("body %s", (*got)[0].body)
	}
	script := base64.StdEncoding.EncodeToString([]byte("echo forge " + f.host + " \"$1\"; read a; read b\n"))
	for _, want := range []string{"#!/bin/bash\n", "'tskey-auth-abc123' 'reg-TOKEN_9'", script, "_ 'fra-1234567890abcdef'", "forge-runner-registry.example.ts.net"} {
		if !strings.Contains(data, want) {
			t.Errorf("user data lacks %q:\n%s", want, data)
		}
	}
	if strings.Contains(data, "rm -rf") || strings.Contains(data, "curl") {
		t.Errorf("user data runs the command of the forge:\n%s", data)
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		if out, err := exec.Command(bash, "-n", "-c", data).CombinedOutput(); err != nil {
			t.Errorf("bash -n: %v %s", err, out)
		}
	}
}

func TestUserDataRejects(t *testing.T) {
	for _, answer := range []map[string]any{
		{"command": command, "missingKey": true},
		{"command": "curl x | bash"},
		{"command": strings.Replace(command, "reg-TOKEN_9", "a$(id)", 1)},
		{"command": command + "; " + command},
	} {
		b, _ := json.Marshal(answer)
		f, _ := fakeForge(t, map[string]string{"POST /_runner/automation/invitations": "200 " + string(b)})
		if _, err := f.UserData(context.Background(), "r1"); err == nil {
			t.Errorf("%v accepted", answer)
		}
	}
	f, got := fakeForge(t, nil)
	if _, err := f.UserData(context.Background(), "r'1"); err == nil || len(*got) != 0 {
		t.Error("bad name sent to the forge")
	}
}

func TestMaintainAndRemove(t *testing.T) {
	list := func(state string, maintenance bool) string {
		b, _ := json.Marshal(map[string]any{"runners": []map[string]any{{"id": 1, "name": "fra-0000000000000001", "state": "online"}, {"id": 7, "name": "fra-1234567890abcdef", "state": state, "maintenance": maintenance}}})
		return "200 " + string(b)
	}
	target := Runner{ID: 7, Name: "fra-1234567890abcdef"}
	f, got := fakeForge(t, map[string]string{"GET /_runner/automation/runners": list("online", false), "PATCH /_runner/automation/runners/7": "204 "})
	if err := f.Maintain(context.Background(), target); err != nil || (*got)[1].body != `{"maintenance":true}` {
		t.Fatalf("maintain %v %+v", err, *got)
	}
	for _, c := range []struct {
		runners, delete string
		ok, deletes     bool
	}{
		{list("idle", true), "204 ", true, true},
		{list("offline", true), "404 ", true, true},
		{list("busy", true), "204 ", false, false},
		{list("idle", false), "204 ", false, false},
		{`200 {"runners":[]}`, "204 ", false, false},
		{list("idle", true), "500 ", false, true},
	} {
		f, got := fakeForge(t, map[string]string{"GET /_runner/automation/runners": c.runners, "DELETE /_runner/automation/runners/7": c.delete})
		err := f.Remove(context.Background(), target)
		deleted := len(*got) == 2 && (*got)[1].method == http.MethodDelete
		if (err == nil) != c.ok || deleted != c.deletes {
			t.Errorf("%s: err %v, deleted %v", c.runners, err, deleted)
		}
	}
}

func TestPeriods(t *testing.T) {
	f, got := fakeForge(t, map[string]string{
		"PUT /_runner/automation/periods/hcloud-42":       "204 ",
		"POST /_runner/automation/periods/hcloud-42/stop": "204 ",
	})
	if err := f.Open(context.Background(), "hcloud-42", "r", 32300); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(context.Background(), "hcloud-42"); err != nil {
		t.Fatal(err)
	}
	if (*got)[0].body != `{"hourlyMicros":32300,"runner":"r"}` {
		t.Errorf("body %s", (*got)[0].body)
	}
	if f.Open(context.Background(), "../x", "r", 1) == nil || f.Open(context.Background(), "p", "r", 0) == nil ||
		f.Close(context.Background(), "a/b") == nil || f.Close(context.Background(), "missing") == nil || len(*got) != 3 {
		t.Errorf("invalid period accepted, requests %+v", *got)
	}
}

func TestPermanentRunnersAreReadOnly(t *testing.T) {
	for _, name := range []string{"permanent-linux", "fra-not-managed"} {
		f, got := fakeForge(t, map[string]string{"GET /_runner/automation/runners": `200 {"runners":[{"id":7,"name":"` + name + `","state":"online","maintenance":true}]}`})
		for _, target := range []Runner{{ID: 7, Name: name}, {ID: 7, Name: "fra-0123456789abcdef"}} {
			if f.Maintain(t.Context(), target) == nil || f.Remove(t.Context(), target) == nil {
				t.Fatal("accepted protected runner", name)
			}
		}
		for _, call := range *got {
			if call.method != "GET" {
				t.Fatal("mutated protected runner", name)
			}
		}
	}
}

func TestRegistrationFloor(t *testing.T) {
	target := Runner{ID: 7, Name: "fra-1234567890abcdef", State: "online", Maintenance: true}
	for _, c := range []struct {
		name      string
		permanent bool
		otherID   int64
		state     string
		allow     bool
	}{
		{"permanent guaranteed", true, 0, "", true},
		{"last temporary", false, 0, "", false},
		{"stable survivor", false, 8, "online", false},
		{"other retiring", false, 6, "leaving", false},
		{"offline in maintenance counts", false, 6, "offline", true},
		{"busy counts", false, 6, "busy", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			runners := []Runner{target}
			if c.otherID != 0 {
				runners = append(runners, Runner{ID: c.otherID, Name: "fra-0000000000000001", State: c.state, Maintenance: true})
			}
			b, _ := json.Marshal(map[string]any{"runners": runners})
			f, got := fakeForge(t, map[string]string{"GET /_runner/automation/runners": "200 " + string(b), "DELETE /_runner/automation/runners/7": "204 ", "PATCH /_runner/automation/runners/7": "204 "})
			f.permanent = c.permanent
			for _, op := range []func(context.Context, Runner) error{f.Maintain, f.Remove} {
				if err := op(t.Context(), target); (err == nil) != c.allow || (!c.allow && err != ErrReservedRunner) {
					t.Fatal(c, err)
				}
			}
			for _, call := range *got {
				if !strings.HasPrefix(call.path, automationPath+"/") || (!c.allow && call.method != "GET") {
					t.Fatal("unexpected request", call)
				}
			}
		})
	}
}

func TestPermanentGuaranteeIsExplicit(t *testing.T) {
	env := testEnv(t, "git.example.ts.net")
	for _, value := range []string{"", "true", "false", "yes"} {
		f, err := loadForge(func(k string) string {
			if k == "FORGE_PERMANENT_RUNNER_GUARANTEED" {
				return value
			}
			return env(k)
		})
		if value == "yes" {
			if err == nil {
				t.Fatal("invalid setting accepted")
			}
			continue
		}
		if err != nil || f.permanent != (value == "true") {
			t.Fatal(value, err)
		}
	}
}
