package driver

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hetznercloud/hcloud-go/v2/hcloud"
)

const (
	ownerLabel   = "forge-runner-autoscale/owner"
	maxUserData  = 32 << 10
	defaultImage = "ubuntu-24.04"
	microPerEuro = 1_000_000
	appName      = "forge-runner-autoscale"
)

var (
	machineName = regexp.MustCompile(`^fra-[0-9a-f]{16}$`)
	labelValue  = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
)

type hetznerConfig struct {
	Token, Location, Owner, Firewall, SSHKey, Image string
	Types                                           []string
}

type hetzner struct {
	c   *hcloud.Client
	cfg hetznerConfig
}

func NewHetzner() (Cloud, error) {
	cfg, err := hetznerConfigFrom(os.Getenv)
	if err != nil {
		return nil, err
	}
	return newHetzner(cfg), nil
}

func hetznerConfigFrom(getenv func(string) string) (hetznerConfig, error) {
	cfg := hetznerConfig{
		Token:    getenv("HCLOUD_TOKEN"),
		Location: getenv("HETZNER_LOCATION"),
		Owner:    getenv("HETZNER_OWNER"),
		Firewall: getenv("HETZNER_FIREWALL"),
		SSHKey:   getenv("HETZNER_SSH_KEY"),
		Image:    getenv("HETZNER_IMAGE"),
	}
	if cfg.Image == "" {
		cfg.Image = defaultImage
	}
	for _, t := range strings.Split(getenv("HETZNER_SERVER_TYPES"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			cfg.Types = append(cfg.Types, t)
		}
	}
	var missing []string
	for k, v := range map[string]string{"HCLOUD_TOKEN": cfg.Token, "HETZNER_LOCATION": cfg.Location, "HETZNER_OWNER": cfg.Owner, "HETZNER_FIREWALL": cfg.Firewall, "HETZNER_SSH_KEY": cfg.SSHKey} {
		if v == "" {
			missing = append(missing, k)
		}
	}
	if len(cfg.Types) == 0 {
		missing = append(missing, "HETZNER_SERVER_TYPES")
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return cfg, fmt.Errorf("hetzner: missing settings: %s", strings.Join(missing, ", "))
	}
	if !labelValue.MatchString(cfg.Owner) {
		return cfg, errors.New("hetzner: HETZNER_OWNER must be a valid label value (1-63 of A-Z a-z 0-9 - _ ., alphanumeric at both ends)")
	}
	return cfg, nil
}

func newHetzner(cfg hetznerConfig, opts ...hcloud.ClientOption) *hetzner {
	opts = append([]hcloud.ClientOption{hcloud.WithToken(cfg.Token), hcloud.WithApplication(appName, "")}, opts...)
	return &hetzner{c: hcloud.NewClient(opts...), cfg: cfg}
}

// Prices returns gross hourly prices in microeuros, server plus its primary IPv4, rounded up.
func (h *hetzner) Prices(ctx context.Context) (map[string]int64, error) {
	p, _, err := h.c.Pricing.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("hetzner pricing: %w", err)
	}
	if p.Currency != "EUR" {
		return nil, fmt.Errorf("hetzner pricing: currency %q, want EUR", p.Currency)
	}
	ipv4 := int64(-1)
	for _, ip := range p.PrimaryIPs {
		if ip.Type != "ipv4" {
			continue
		}
		for _, l := range ip.Pricings {
			if l.Location == h.cfg.Location {
				if ipv4, err = micro(l.Hourly.Gross); err != nil {
					return nil, fmt.Errorf("hetzner pricing: ipv4: %w", err)
				}
			}
		}
	}
	if ipv4 < 0 {
		return nil, fmt.Errorf("hetzner pricing: no ipv4 price in %s", h.cfg.Location)
	}
	out := map[string]int64{}
	for _, st := range p.ServerTypes {
		if st.ServerType == nil || !slices.Contains(h.cfg.Types, st.ServerType.Name) {
			continue
		}
		for _, l := range st.Pricings {
			if l.Location == nil || l.Location.Name != h.cfg.Location {
				continue
			}
			v, err := micro(l.Hourly.Gross)
			if err != nil {
				return nil, fmt.Errorf("hetzner pricing: %s: %w", st.ServerType.Name, err)
			}
			out[st.ServerType.Name] = v + ipv4
		}
	}
	// A type missing from the map is not sold in this location; the caller must not create it.
	if len(out) == 0 {
		return nil, fmt.Errorf("hetzner pricing: none of %v sold in %s", h.cfg.Types, h.cfg.Location)
	}
	return out, nil
}

func micro(gross string) (int64, error) { return scaled(gross, microPerEuro) }

// scaled multiplies a decimal price by factor and rounds up.
func scaled(price string, factor int64) (int64, error) {
	r, ok := new(big.Rat).SetString(price)
	if !ok || r.Sign() < 0 {
		return 0, fmt.Errorf("bad price %q", price)
	}
	r.Mul(r, big.NewRat(factor, 1))
	q, m := new(big.Int).QuoRem(r.Num(), r.Denom(), new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("price %q out of range", price)
	}
	return q.Int64(), nil
}

func (h *hetzner) List(ctx context.Context) ([]Machine, error) {
	servers, err := h.c.Server.AllWithOpts(ctx, hcloud.ServerListOpts{ListOpts: hcloud.ListOpts{LabelSelector: ownerLabel + "==" + h.cfg.Owner}})
	if err != nil {
		return nil, fmt.Errorf("hetzner list: %w", err)
	}
	var out []Machine
	for _, s := range servers {
		// Double-check: never trust the server-side selector alone.
		if h.owns(s) {
			out = append(out, toMachine(s))
		}
	}
	return out, nil
}

func (h *hetzner) owns(s *hcloud.Server) bool {
	return s != nil && s.Labels[ownerLabel] == h.cfg.Owner && ManagedName(s.Name)
}

func toMachine(s *hcloud.Server) Machine {
	m := Machine{ID: strconv.FormatInt(s.ID, 10), Name: s.Name, Created: s.Created}
	if s.ServerType != nil {
		m.Type = s.ServerType.Name
	}
	return m
}

func (h *hetzner) Create(ctx context.Context, name, kind, userData string) (Machine, error) {
	switch {
	case !machineName.MatchString(name):
		return Machine{}, fmt.Errorf("hetzner create: name %q must match %s", name, machineName)
	case !slices.Contains(h.cfg.Types, kind):
		return Machine{}, fmt.Errorf("hetzner create: type %q not in HETZNER_SERVER_TYPES", kind)
	case userData == "" || len(userData) > maxUserData:
		return Machine{}, fmt.Errorf("hetzner create: user data must be 1..%d bytes, got %d", maxUserData, len(userData))
	}
	fw, _, err := h.c.Firewall.Get(ctx, h.cfg.Firewall)
	if err != nil || fw == nil {
		return Machine{}, fmt.Errorf("hetzner create: firewall %q not found: %v", h.cfg.Firewall, err)
	}
	key, _, err := h.c.SSHKey.Get(ctx, h.cfg.SSHKey)
	if err != nil || key == nil {
		return Machine{}, fmt.Errorf("hetzner create: ssh key %q not found: %v", h.cfg.SSHKey, err)
	}
	// The SDK may retry a timed-out POST; the unique name makes a second create fail instead of duplicating.
	res, _, err := h.c.Server.Create(ctx, hcloud.ServerCreateOpts{
		Name:             name,
		ServerType:       &hcloud.ServerType{Name: kind},
		Image:            &hcloud.Image{Name: h.cfg.Image},
		Location:         &hcloud.Location{Name: h.cfg.Location},
		SSHKeys:          []*hcloud.SSHKey{{ID: key.ID}},
		Firewalls:        []*hcloud.ServerCreateFirewall{{Firewall: hcloud.Firewall{ID: fw.ID}}},
		PublicNet:        &hcloud.ServerCreatePublicNet{EnableIPv4: true, EnableIPv6: true},
		UserData:         userData,
		StartAfterCreate: hcloud.Ptr(true),
		Labels:           map[string]string{ownerLabel: h.cfg.Owner},
	})
	if err != nil {
		return Machine{}, fmt.Errorf("hetzner create %s: %w", name, err)
	}
	if res.Server == nil {
		return Machine{}, fmt.Errorf("hetzner create %s: empty response", name)
	}
	return toMachine(res.Server), nil
}

// Delete refetches the server by ID and deletes it only if it is still ours and still has the expected name.
func (h *hetzner) Delete(ctx context.Context, m Machine) error {
	id, err := strconv.ParseInt(m.ID, 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("hetzner delete: bad id %q", m.ID)
	}
	s, _, err := h.c.Server.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("hetzner delete %s: %w", m.ID, err)
	}
	if s == nil {
		return nil
	}
	if !h.owns(s) || s.Name != m.Name {
		return fmt.Errorf("hetzner delete %s: refused, server %q is not the expected owned machine %q", m.ID, s.Name, m.Name)
	}
	if _, _, err := h.c.Server.DeleteWithResult(ctx, s); err != nil {
		return fmt.Errorf("hetzner delete %s: %w", m.ID, err)
	}
	return nil
}
