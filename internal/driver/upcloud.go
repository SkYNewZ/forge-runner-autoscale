package driver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	upcloudAPI = "https://api.upcloud.com/1.3"
	// UpCloud's public template of Ubuntu Server 24.04 LTS, the same in every zone.
	upcloudUbuntu = "01000000-0000-4000-8000-000030240200"
)

// UpCloud's public firewall is stateless and would drop DNS replies, so the machine filters its own inbound traffic.
// The mangle table comes before Docker's port forwarding, whose bridges never start with "e", unlike the network cards.
// As a unit, the filter precedes the network at each boot, and Docker does not start without it.
const inboundFilter = `[[ $(ip -4 route show default) =~ \ dev\ e ]] || exit 1
cat >/usr/local/sbin/inbound-filter <<'FILTER' || exit 1
#!/bin/bash
for t in iptables ip6tables; do
  rule=(PREROUTING -i e+ -m conntrack --ctstate NEW -j DROP)
  $t -w -t mangle -C "${rule[@]}" 2>/dev/null || $t -w -t mangle -A "${rule[@]}" || exit 1
done
FILTER
cat >/etc/systemd/system/inbound-filter.service <<'UNIT' || exit 1
[Unit]
DefaultDependencies=no
Wants=network-pre.target
After=local-fs.target
Before=network-pre.target docker.service
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/inbound-filter
[Install]
WantedBy=multi-user.target
RequiredBy=docker.service
UNIT
chmod 755 /usr/local/sbin/inbound-filter && systemctl daemon-reload && systemctl enable --now inbound-filter || exit 1
`

var (
	upcloudZone = regexp.MustCompile(`^[a-z]{2}-[a-z]{3}[0-9]+$`)
	upcloudUUID = regexp.MustCompile(`^[0-9a-f-]{36}$`)
	sshPublic   = regexp.MustCompile(`^(ssh-|ecdsa-|sk-)[^\r\n]+$`)
)

type upcloudConfig struct {
	Token, Zone, Owner, SSHKey, Template string
	VAT                                  int64
	Plans                                []string
}

type upcloud struct {
	base   string
	client *http.Client
	cfg    upcloudConfig
	known  map[string]Machine
}

func NewUpCloud() (Cloud, error) {
	cfg, err := upcloudConfigFrom(os.Getenv)
	if err != nil {
		return nil, err
	}
	return &upcloud{upcloudAPI, forgeClient(), cfg, map[string]Machine{}}, nil
}

func upcloudConfigFrom(getenv func(string) string) (upcloudConfig, error) {
	cfg := upcloudConfig{
		Token:    getenv("UPCLOUD_TOKEN"),
		Zone:     getenv("UPCLOUD_ZONE"),
		Owner:    getenv("UPCLOUD_OWNER"),
		SSHKey:   getenv("UPCLOUD_SSH_KEY"),
		Template: cmp.Or(getenv("UPCLOUD_TEMPLATE"), upcloudUbuntu),
		Plans:    strings.Fields(strings.ReplaceAll(getenv("UPCLOUD_PLANS"), ",", " ")),
	}
	vat, err := strconv.ParseInt(getenv("UPCLOUD_VAT_PERCENT"), 10, 64)
	cfg.VAT = vat
	switch {
	case cfg.Token == "":
		return cfg, errors.New("UPCLOUD_TOKEN is empty")
	case !upcloudZone.MatchString(cfg.Zone):
		return cfg, errors.New("UPCLOUD_ZONE must be a zone such as fi-hel1")
	case !labelValue.MatchString(cfg.Owner):
		return cfg, errors.New("UPCLOUD_OWNER must be 1-63 of A-Z a-z 0-9 - _ ., alphanumeric at both ends")
	case len(cfg.Plans) == 0:
		return cfg, errors.New("UPCLOUD_PLANS is empty")
	case !sshPublic.MatchString(cfg.SSHKey):
		return cfg, errors.New("UPCLOUD_SSH_KEY must be one OpenSSH public key")
	case !upcloudUUID.MatchString(cfg.Template):
		return cfg, errors.New("UPCLOUD_TEMPLATE must be a storage UUID")
	case err != nil || vat < 0 || vat > 50:
		return cfg, errors.New("UPCLOUD_VAT_PERCENT must be a whole number from 0 to 50")
	}
	return cfg, nil
}

func (u *upcloud) call(ctx context.Context, method, path string, body, out any) error {
	refused, err := callJSON(ctx, u.client, "upcloud", u.base, u.cfg.Token, method, path, body, out)
	// Only the code is kept: a message could echo the user data and its secrets.
	var e struct {
		Error struct {
			Code string `json:"error_code"`
		}
	}
	if json.Unmarshal(refused, &e) == nil && e.Error.Code != "" {
		return fmt.Errorf("%w %.60q", err, e.Error.Code)
	}
	return err
}

// Prices returns gross hourly prices in microeuros. Each allowed plan includes its disk and one IPv4.
func (u *upcloud) Prices(ctx context.Context) (map[string]int64, error) {
	var r struct {
		Prices struct{ Zone []map[string]json.RawMessage }
	}
	if err := u.call(ctx, http.MethodGet, "/price", nil, &r); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, zone := range r.Prices.Zone {
		if string(zone["name"]) != strconv.Quote(u.cfg.Zone) {
			continue
		}
		for _, plan := range u.cfg.Plans {
			raw, ok := zone["server_plan_"+plan]
			if !ok {
				continue
			}
			var p struct{ Price json.Number }
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, fmt.Errorf("upcloud price of %s: %w", plan, err)
			}
			// Net cents to gross microeuros: 10 000 per cent, times (100 + VAT) / 100.
			v, err := scaled(p.Price.String(), 100*(100+u.cfg.VAT))
			if err != nil {
				return nil, fmt.Errorf("upcloud price of %s: %w", plan, err)
			}
			out[plan] = v
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("upcloud: none of %v sold in %s", u.cfg.Plans, u.cfg.Zone)
	}
	return out, nil
}

type upcloudServer struct {
	UUID, Title, Plan, State string
	Created                  int64
	Labels                   struct {
		Label []struct{ Key, Value string }
	}
}

func (u *upcloud) owns(s upcloudServer) bool {
	return ManagedName(s.Title) && slices.Contains(s.Labels.Label, struct{ Key, Value string }{ownerLabel, u.cfg.Owner})
}

func (s upcloudServer) machine() Machine {
	return Machine{ID: s.UUID, Name: s.Title, Type: s.Plan, Created: time.Unix(s.Created, 0)}
}

func (u *upcloud) get(ctx context.Context, id string) (upcloudServer, error) {
	var r struct{ Server upcloudServer }
	err := u.call(ctx, http.MethodGet, "/server/"+id, nil, &r)
	return r.Server, err
}

func (u *upcloud) List(ctx context.Context) ([]Machine, error) {
	var r struct {
		Servers *struct{ Server []upcloudServer }
	}
	if err := u.call(ctx, http.MethodGet, "/server?limit=100&label="+url.QueryEscape(ownerLabel+"="+u.cfg.Owner), nil, &r); err != nil {
		return nil, err
	}
	if r.Servers == nil {
		return nil, errors.New("upcloud: no server list in the answer")
	}
	var out []Machine
	for _, s := range r.Servers.Server {
		if !u.owns(s) {
			continue
		}
		// Only the detail carries the creation time, which never changes: one request per server, not one per tick.
		if m, ok := u.known[s.UUID]; ok {
			out = append(out, m)
			continue
		}
		d, err := u.get(ctx, s.UUID)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if d.Created <= 0 {
			return nil, fmt.Errorf("upcloud: server %s has no creation time", s.UUID)
		}
		u.known[s.UUID] = d.machine()
		out = append(out, u.known[s.UUID])
	}
	return out, nil
}

func (u *upcloud) Create(ctx context.Context, name, kind, userData string) (Machine, error) {
	const shebang = "#!/bin/bash\n"
	script, ok := strings.CutPrefix(userData, shebang)
	script = shebang + inboundFilter + script
	switch {
	case !ManagedName(name):
		return Machine{}, fmt.Errorf("upcloud create: name %q must match %s", name, machineName)
	case !slices.Contains(u.cfg.Plans, kind):
		return Machine{}, fmt.Errorf("upcloud create: plan %q not in UPCLOUD_PLANS", kind)
	case !ok || len(script) > maxUserData:
		return Machine{}, fmt.Errorf("upcloud create: user data must be a bash script of at most %d bytes", maxUserData)
	}
	var plans struct {
		Plans struct {
			Plan []struct {
				Name string
				Size int    `json:"storage_size"`
				Tier string `json:"storage_tier"`
			}
		}
	}
	if err := u.call(ctx, http.MethodGet, "/plan", nil, &plans); err != nil {
		return Machine{}, err
	}
	disk := map[string]any{"action": "clone", "storage": u.cfg.Template, "title": name}
	for _, p := range plans.Plans.Plan {
		if p.Name == kind && p.Size > 0 {
			disk["size"], disk["tier"] = p.Size, p.Tier
		}
	}
	if disk["size"] == nil {
		return Machine{}, fmt.Errorf("upcloud create: plan %q unknown or sold without a disk", kind)
	}
	type list = map[string]any
	body := list{"server": list{
		"zone": u.cfg.Zone, "title": name, "hostname": name, "plan": kind,
		"metadata": "yes", "password_delivery": "none", "simple_backup": "no", "user_data": script,
		"labels":          list{"label": []list{{"key": ownerLabel, "value": u.cfg.Owner}}},
		"login_user":      list{"username": "root", "ssh_keys": list{"ssh_key": []string{u.cfg.SSHKey}}},
		"storage_devices": list{"storage_device": []list{disk}},
		"networking": list{"interfaces": list{"interface": []list{
			{"type": "public", "ip_addresses": list{"ip_address": []list{{"family": "IPv4"}}}},
		}}},
	}}
	var r struct{ Server upcloudServer }
	if err := u.call(ctx, http.MethodPost, "/server", body, &r); err != nil {
		return Machine{}, err
	}
	if !upcloudUUID.MatchString(r.Server.UUID) || r.Server.Created <= 0 {
		return Machine{}, fmt.Errorf("upcloud create %s: incomplete answer", name)
	}
	return r.Server.machine(), nil
}

// Delete stops a running server and deletes a stopped one with its disk. The engine calls it until the server is gone.
func (u *upcloud) Delete(ctx context.Context, m Machine) error {
	if !upcloudUUID.MatchString(m.ID) {
		return fmt.Errorf("upcloud delete: bad id %q", m.ID)
	}
	s, err := u.get(ctx, m.ID)
	if errors.Is(err, errNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !u.owns(s) || s.Title != m.Name {
		return fmt.Errorf("upcloud delete %s: refused, server %q is not the expected owned machine %q", m.ID, s.Title, m.Name)
	}
	switch s.State {
	case "maintenance":
		return nil
	case "started":
		return u.call(ctx, http.MethodPost, "/server/"+m.ID+"/stop", map[string]any{"stop_server": map[string]string{"stop_type": "hard"}}, nil)
	}
	err = u.call(ctx, http.MethodDelete, "/server/"+m.ID+"?storages=1&backups=delete", nil, nil)
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}
