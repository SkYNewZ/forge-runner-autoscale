package driver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const automationPath = "/_runner/automation"

var (
	errNotFound = errors.New("not found")

	hostRe   = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	periodRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	// Only the two invitation secrets are needed, never the command itself., never the command itself.
	commandRe = regexp.MustCompile(`printf '%s\\n' '(tskey-[^' ]+)' '([^' ]+)' \|`)
	authKeyRe = regexp.MustCompile(`^tskey-[A-Za-z0-9-]+$`)
	secondRe  = regexp.MustCompile(`^[A-Za-z0-9._~:/+=-]+$`)
)

type forge struct {
	base, host, registry, token string
	permanent                   bool
	bootstrap                   []byte
	client                      *http.Client
}

func NewForge() (Forge, error) { return loadForge(os.Getenv) }

func loadForge(env func(string) string) (*forge, error) {
	f := &forge{
		host:     env("FORGE_HOST"),
		token:    env("FORGE_TOKEN"),
		registry: env("FORGE_REGISTRY_HOST"),
	}
	switch env("FORGE_PERMANENT_RUNNER_GUARANTEED") {
	case "true":
		f.permanent = true
	case "", "false":
	default:
		return nil, errors.New("FORGE_PERMANENT_RUNNER_GUARANTEED must be true or false")
	}
	switch {
	case !hostRe.MatchString(f.host):
		return nil, errors.New("FORGE_HOST must be a host name such as git.example.ts.net")
	case f.token == "":
		return nil, errors.New("FORGE_TOKEN is empty")
	case !hostRe.MatchString(f.registry):
		return nil, errors.New("FORGE_REGISTRY_HOST must be a host name such as registry.example.ts.net")
	}
	path := env("FORGE_BOOTSTRAP_FILE")
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("FORGE_BOOTSTRAP_FILE: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("FORGE_BOOTSTRAP_FILE %s must be a regular file writable by its owner only", path)
	}
	if f.bootstrap, err = os.ReadFile(path); err != nil {
		return nil, fmt.Errorf("FORGE_BOOTSTRAP_FILE: %w", err)
	}
	if len(bytes.TrimSpace(f.bootstrap)) == 0 {
		return nil, fmt.Errorf("FORGE_BOOTSTRAP_FILE %s is empty", path)
	}
	f.base = "https://" + f.host
	f.client = forgeClient()
	return f, nil
}
func forgeClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		// A redirect could carry the token elsewhere: treat it as an error.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (f *forge) call(ctx context.Context, method, path string, body, out any) error {
	token := ""
	if strings.HasPrefix(path, automationPath+"/") {
		token = f.token
	}
	_, err := callJSON(ctx, f.client, "forge", f.base, token, method, path, body, out)
	return err
}

// callJSON sends body as JSON when not nil and decodes a 2xx answer into out when not nil.
// A refused answer is returned but kept out of the error: it could echo a secret.
func callJSON(ctx context.Context, client *http.Client, service, base, token, method, path string, body, out any) ([]byte, error) {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, in)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s %s: %w", service, method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("%s %s %s: %w", service, method, path, err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%s %s %s: %w", service, method, path, errNotFound)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return data, fmt.Errorf("%s %s %s: status %d", service, method, path, resp.StatusCode)
	case out == nil:
		return nil, nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return nil, fmt.Errorf("%s %s %s: bad JSON: %w", service, method, path, err)
	}
	return nil, nil
}

func (l Load) waiting() (count, age int, err error) {
	if l.Jobs == nil || *l.Jobs < 0 {
		return 0, 0, errors.New("forge queue: invalid jobs")
	}
	if *l.Jobs == 0 && string(l.OldestSeconds) == "null" {
		return 0, 0, nil
	}
	if *l.Jobs == 0 || string(l.OldestSeconds) == "null" || json.Unmarshal(l.OldestSeconds, &age) != nil || age < 0 {
		return 0, 0, errors.New("forge queue: invalid oldestSeconds")
	}
	return *l.Jobs, age, nil
}

func (f *forge) Queue(ctx context.Context) (Queue, error) {
	var s Stats
	if err := f.call(ctx, http.MethodGet, automationPath+"/queue", nil, &s); err != nil {
		return Queue{}, err
	}
	total, age, err := s.waiting()
	if err != nil {
		return Queue{}, err
	}
	// Forge v0.12 and older send only the two totals.
	if s.Last24Hours == nil && s.ByOS == nil && s.ByLabels == nil {
		return Queue{Count: total, OldestSeconds: age}, nil
	}
	if s.Last24Hours == nil || s.ByOS == nil || s.ByLabels == nil {
		return Queue{}, errors.New("forge queue: incomplete statistics")
	}
	for _, groups := range [][]Load{s.ByOS, s.ByLabels} {
		sum := 0
		for _, g := range groups {
			count, _, err := g.waiting()
			if err != nil {
				return Queue{}, err
			}
			if g.OS == "" || g.Last24Hours == nil {
				return Queue{}, errors.New("forge queue: incomplete group")
			}
			sum += count
		}
		// A lost group would otherwise read as an empty queue.
		if sum != total {
			return Queue{}, errors.New("forge queue: groups do not add up to jobs")
		}
	}
	q := Queue{Stats: &s}
	if i := slices.IndexFunc(s.ByOS, func(g Load) bool { return g.OS == "linux" }); i >= 0 {
		q.Count, q.OldestSeconds, err = s.ByOS[i].waiting()
	}
	return q, err
}

func (f *forge) Runners(ctx context.Context) ([]Runner, error) {
	var r struct{ Runners *[]Runner }
	if err := f.call(ctx, http.MethodGet, automationPath+"/runners", nil, &r); err != nil {
		return nil, err
	}
	if r.Runners == nil {
		return nil, errors.New("forge runners: no runners list in the answer")
	}
	for _, x := range *r.Runners {
		if x.ID <= 0 || x.Name == "" || x.State == "" {
			return nil, fmt.Errorf("forge runners: incomplete runner %d %q", x.ID, x.Name)
		}
	}
	return *r.Runners, nil
}

func (f *forge) UserData(ctx context.Context, name string) (string, error) {
	if !nameRe.MatchString(name) {
		return "", fmt.Errorf("runner name %q: only letters, digits, dot, dash, underscore", name)
	}
	var r struct {
		Command    string
		MissingKey bool
	}
	if err := f.call(ctx, http.MethodPost, automationPath+"/invitations", map[string]string{"name": name}, &r); err != nil {
		return "", err
	}
	if r.MissingKey {
		return "", errors.New("forge invitation: the forge has no Tailscale client for the runners")
	}
	m := commandRe.FindAllStringSubmatch(r.Command, -1)
	if len(m) != 1 || !authKeyRe.MatchString(m[0][1]) || !secondRe.MatchString(m[0][2]) {
		return "", errors.New("forge invitation: the command does not hold the two expected secrets")
	}
	script := strings.ReplaceAll(string(f.bootstrap), "@NAME@", "forge")
	script = strings.ReplaceAll(script, "@HOST@", f.host)
	return fmt.Sprintf(userDataTemplate,
		strings.ReplaceAll(hostsWorkaround, "@REGISTRY@", f.registry),
		m[0][1], m[0][2], base64.StdEncoding.EncodeToString([]byte(script)), name), nil
}

// Every value placed in single quotes below matched a strict pattern first, so none can close the quote.
const userDataTemplate = `#!/bin/bash
set -eu
(%s) >/dev/null 2>&1 &
printf '%%s\n' '%s' '%s' | bash -ceu "$(printf %%s '%s' | base64 -d)" _ '%s'
`

// Docker on the machine pulls the job images, and only the relay knows the registry; cloud-init rewrites /etc/hosts at boot from its template.
const hostsWorkaround = `a=''
for i in $(seq 300); do
  a=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' forge-runner-@REGISTRY@ 2>/dev/null) && [ -n "$a" ] && break; sleep 2; done
[ -n "$a" ] || exit 0
for f in /etc/hosts /etc/cloud/templates/hosts.debian.tmpl; do grep -qF @REGISTRY@ $f || echo "$a @REGISTRY@" >>$f; done`

var ErrReservedRunner = errors.New("retaining one script runner without a guaranteed permanent registration")

// A stable survivor prevents concurrent retirements from counting each other.
func (f *forge) canRetire(list []Runner, targetID int64) error {
	if f.permanent {
		return nil
	}
	for _, r := range list {
		if r.ID < targetID && r.State != "leaving" {
			return nil
		}
	}
	return ErrReservedRunner
}

func (f *forge) Maintain(ctx context.Context, target Runner) error {
	list, err := f.Runners(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.ID == target.ID && r.Name == target.Name && ManagedName(r.Name) {
			id := r.ID
			if err := f.canRetire(list, id); err != nil {
				return err
			}
			return f.call(ctx, http.MethodPatch, runnerPath(id), map[string]bool{"maintenance": true}, nil)
		}

	}
	return errors.New("runner identity not confirmed")
}

func (f *forge) Remove(ctx context.Context, target Runner) error {
	id := target.ID
	list, err := f.Runners(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.ID != id {
			continue
		}
		if !ManagedName(r.Name) || r.Name != target.Name {
			return errors.New("runner identity mismatch")
		}
		if !r.Maintenance {
			return fmt.Errorf("runner %d (%s) is not in maintenance: refusing to remove it", id, r.Name)
		}
		if r.State != "online" && r.State != "idle" && r.State != "offline" {
			return fmt.Errorf("runner %d (%s) is still busy", id, r.Name)
		}
		if err := f.canRetire(list, id); err != nil {
			return err
		}
		if err := f.call(ctx, http.MethodDelete, runnerPath(id), nil, nil); err != nil && !errors.Is(err, errNotFound) {
			return err
		}
		return nil
	}
	return errors.New("runner missing before removal")
}

func (f *forge) Open(ctx context.Context, id, name string, rate int64) error {
	if !periodRe.MatchString(id) || !nameRe.MatchString(name) || rate <= 0 {
		return fmt.Errorf("cost period %q for %q at %d: invalid", id, name, rate)
	}
	return f.call(ctx, http.MethodPut, automationPath+"/periods/"+id,
		map[string]any{"runner": name, "hourlyMicros": rate}, nil)
}

func (f *forge) Close(ctx context.Context, id string) error {
	if !periodRe.MatchString(id) {
		return fmt.Errorf("cost period %q: invalid", id)
	}
	return f.call(ctx, http.MethodPost, automationPath+"/periods/"+id+"/stop", nil, nil)
}

func runnerPath(id int64) string { return automationPath + "/runners/" + strconv.FormatInt(id, 10) }
