package control

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"forge-runner-autoscale/internal/driver"
)

type Settings struct {
	Type                        string
	Limit, Wait, Cooldown, Idle int
	Budget, MaxRate             int64
}
type Window struct {
	ID         string
	Start, End time.Time
	Settings
}
type Phase string

const (
	Pending  Phase = "pending"
	Starting Phase = "starting"
	Busy     Phase = "busy"
	Idle     Phase = "idle"
	Offline  Phase = "offline"
	Draining Phase = "draining"
	Deleting Phase = "deleting"
)

func (p Phase) Valid() bool {
	switch p {
	case Pending, Starting, Busy, Idle, Offline, Draining, Deleting:
		return true
	}
	return false
}

type Lease struct {
	driver.Machine
	Provider                             string
	Window                               string
	Phase                                Phase
	Rate                                 int64
	Deadline, IdleSince, DeleteRequested time.Time
	Removed                              bool
	Registered, Period                   bool
	RunnerID                             int64
}

// period is the cost period key on the forge. Hetzner keeps the prefix of the periods already recorded.
func (r Lease) period() string {
	if r.Provider == "hetzner" {
		return "hcloud-" + r.ID
	}
	return r.Provider + "-" + r.ID
}

type Receipt struct {
	Name, Type, Window string
	Provider           string
	Created, Ended     time.Time
	Cost               int64
}
type Event struct {
	At   time.Time
	Text string
}
type State struct {
	Window       Window
	Active       []Lease
	History      []Receipt
	Events       []Event
	LastAdd      time.Time
	BlockedSince time.Time
	Requested    bool
	Revision     uint64
	Closing      []string
}

func initial() State {
	return State{Window: Window{Settings: Settings{Type: "cpx42", Limit: 2, Wait: 5, Cooldown: 10, Idle: 15, Budget: 4000000, MaxRate: 150000}}}
}
func id() string { var b [8]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func (s *State) log(t time.Time, msg string) {
	s.Events = append([]Event{{t, msg}}, s.Events...)
	if len(s.Events) > 80 {
		s.Events = s.Events[:80]
	}
}
func (s *State) open(t time.Time) bool { return s.Window.ID != "" && t.Before(s.Window.End) }
func charge(start, end time.Time, rate int64) int64 {
	return max(1, int64((end.Sub(start)+time.Hour-1)/time.Hour)) * rate
}
func (s *State) reserved() int64 {
	var total int64
	for _, r := range s.History {
		if r.Window == s.Window.ID {
			total += r.Cost
		}
	}
	for _, r := range s.Active {
		if r.Window == s.Window.ID {
			total += charge(r.Created, s.Window.End, r.Rate)
		}
	}
	return total
}
func (s *State) allow(t time.Time, rate int64, manual bool) error {
	w := s.Window
	if rate <= 0 || rate > w.MaxRate {
		return errors.New("Tarif horaire indisponible ou supérieur au plafond.")
	}
	if len(s.Active) >= w.Limit {
		return errors.New("Nombre maximal de runners atteint.")
	}
	if manual {
		return nil
	}
	if s.open(t) {
		if s.reserved()+charge(t, w.End, rate) > w.Budget {
			return errors.New("Budget insuffisant pour couvrir la fin de la fenêtre.")
		}
	} else {
		return errors.New("Fenêtre fermée.")
	}
	return nil
}
func load(path string) (State, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return initial(), nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err = json.Unmarshal(b, &s); err != nil {
		return State{}, err
	}
	// Leases saved before UpCloud was added name no provider.
	for i := range s.Active {
		s.Active[i].Provider = cmp.Or(s.Active[i].Provider, "hetzner")
	}
	for i := range s.History {
		s.History[i].Provider = cmp.Or(s.History[i].Provider, "hetzner")
	}
	for _, r := range s.Active {
		if !r.Phase.Valid() || !driver.ManagedName(r.Name) || r.Rate <= 0 {
			return State{}, errors.New("invalid lease")
		}
	}
	return s, nil
}
func save(path string, s State) error {
	if path == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(s)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
