package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"forge-runner-autoscale/internal/driver"
)

type View struct {
	State
	Prices                  map[string]map[string]int64
	Provider                string
	Queue                   driver.Queue
	QueueAt                 time.Time
	Mode, Warning, Decision string
	Now                     time.Time
}
type Engine struct {
	View
	clouds map[string]driver.Cloud
	forge  driver.Forge
	path   string
	notify func(string)
}

// Two silent providers must leave the 50 s tick enough time to retire the runners of a healthy one.
const providerTimeout = 8 * time.Second

// New runs the window on provider. Manual runners may use any of the clouds.
func New(mode, dir, provider string, clouds map[string]driver.Cloud, f driver.Forge, notify func(string)) (*Engine, error) {
	if mode != "demo" && mode != "live" && mode != "observe" {
		return nil, errors.New("invalid mode")
	}
	if clouds[provider] == nil {
		return nil, fmt.Errorf("provider %q is not configured", provider)
	}
	e := &Engine{clouds: clouds, forge: f, notify: notify}
	e.Mode = mode
	e.Provider = provider
	if dir != "" {
		e.path = filepath.Join(dir, mode+".json")
	}
	s, err := load(e.path)
	if err != nil {
		return nil, err
	}
	e.State = s
	// Without its driver a billed machine could never be deleted.
	for _, r := range s.Active {
		if clouds[r.Provider] == nil {
			return nil, fmt.Errorf("runner %s is still active at %s: configure that provider until it is retired", r.Name, r.Provider)
		}
	}
	return e, nil
}
func (e *Engine) persist() error {
	if err := save(e.path, e.State); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}
func (e *Engine) announce(msg string) {
	e.log(e.Now, msg)
	if e.notify != nil {
		e.notify(msg)
	}
}
func (e *Engine) launch(ctx context.Context, provider, kind string, duration time.Duration) error {
	manual := duration > 0
	rate := e.Prices[provider][kind]
	if err := e.allow(e.Now, rate, manual); err != nil {
		return err
	}
	if e.Mode != "live" && e.Mode != "demo" {
		return errors.New("Création désactivée en observation.")
	}
	name := "fra-" + id()
	data, err := e.forge.UserData(ctx, name)
	if err != nil {
		return err
	}
	if e.Mode == "live" && !manual && time.Until(e.Window.End) < time.Minute {
		return errors.New("authorization expired")
	}
	r := Lease{Machine: driver.Machine{Name: name, Created: e.Now, Type: kind}, Provider: provider, Phase: Pending, Rate: rate, Deadline: e.Now.Add(duration)}
	if !manual {
		r.Window = e.Window.ID
		r.Deadline = e.Window.End
	}
	e.Active = append(e.Active, r)
	e.LastAdd = e.Now
	e.Requested = false
	e.log(e.Now, "Création demandée · "+name)
	if err = e.persist(); err != nil {
		return err
	}
	m, err := e.clouds[provider].Create(ctx, name, kind, data)
	if err != nil {
		return err
	}
	if m.Name != name || m.ID == "" || m.Type != kind {
		return errors.New("unexpected server identity")
	}
	a := &e.Active[len(e.Active)-1]
	a.Machine = m
	a.Phase = Starting
	return e.persist()
}
func (e *Engine) reconcile(ctx context.Context, r *Lease, m driver.Machine, j driver.Runner, queueKnown bool) (bool, error) {
	t := e.Now
	if !driver.ManagedName(r.Name) || (j.ID != 0 && j.Name != r.Name) {
		return false, errors.New("protected or unmanaged runner")
	}
	if (r.Registered || r.RunnerID != 0) && j.ID == 0 && !r.Removed && m.ID != "" {
		return false, errors.New("known runner missing without confirmed removal")
	}
	if m.ID == "" && r.ID != "" && r.Phase == Starting && t.Sub(r.Created) < 15*time.Minute {
		return false, errors.New("waiting for server visibility")
	}
	if m.ID == "" && r.ID == "" {
		if t.Sub(r.Created) < 15*time.Minute {
			return false, nil
		}
		if j.ID != 0 {
			return false, errors.New("runner found without confirmed server")
		}
		e.log(t, "Création non confirmée · "+r.Name)
		return true, nil
	}
	if m.ID != "" {
		if m.Name != r.Name {
			return false, errors.New("unexpected machine name")
		}
		if (r.ID != "" && m.ID != r.ID) || m.Type != r.Type || m.Created.IsZero() {
			return false, errors.New("server identity mismatch")
		}
		r.Machine = m
		if r.Phase == Pending {
			r.Phase = Starting
		}
	}
	if j.ID != 0 && r.RunnerID != 0 && j.ID != r.RunnerID {
		return false, errors.New("runner identity mismatch")
	}
	if j.ID != 0 {
		if r.Removed {
			return false, nil
		}
		r.RunnerID = j.ID
	}
	if m.ID == "" && r.Phase != Deleting {
		r.Phase = Draining
	}
	if !t.Before(r.Deadline) && r.Phase != Deleting {
		r.Phase = Draining
	}
	online := j.State == "online" || j.State == "idle" || j.State == "busy"
	if online && !r.Registered {
		r.Registered = true
		e.announce("Runner en ligne · " + r.Name)
	}
	if r.Phase != Draining && r.Phase != Deleting {
		if online {
			if j.State == "busy" {
				r.Phase = Busy
				r.IdleSince = time.Time{}
			} else {
				r.Phase = Idle
				if r.IdleSince.IsZero() {
					r.IdleSince = t
				}
				if r.Window != "" && queueKnown && t.Sub(r.IdleSince) >= time.Duration(e.Window.Idle)*time.Minute && t.Sub(r.Created)%time.Hour >= 55*time.Minute {
					if e.Queue.Count > 0 {
						e.BlockedSince = t.Add(-time.Duration(e.Queue.OldestSeconds) * time.Second)
					}
					r.Phase = Draining
				}
			}
		} else {
			r.IdleSince = time.Time{}
			if r.Registered {
				r.Phase = Offline
			}
			if t.Sub(r.Created) >= 15*time.Minute {
				r.Phase = Draining
			}
		}
		if j.Maintenance {
			r.Phase = Draining
		}
	}
	if online && !r.Period && m.ID != "" {
		err := e.forge.Open(ctx, r.period(), r.Name, r.Rate)
		if err != nil && r.Phase != Draining {
			return false, err
		}
		if err != nil {
			slog.Warn("cost period unavailable during retirement", "error", err)
		}
		r.Period = err == nil
	}
	if r.Phase != Draining && r.Phase != Deleting {
		return false, nil
	}
	if j.ID != 0 {
		if !j.Maintenance {
			return false, e.forge.Maintain(ctx, j)
		}
		if j.State == "busy" || j.State == "leaving" {
			return false, nil
		}
		if j.State != "online" && j.State != "idle" && j.State != "offline" {
			return false, errors.New("unknown runner state")
		}
		if err := e.forge.Remove(ctx, j); err != nil {
			return false, err
		}
		r.Removed = true
		return false, e.persist()
	}
	if m.ID != "" {
		if r.RunnerID == 0 && t.Sub(r.Created) < 15*time.Minute {
			return false, nil
		}
		r.Phase = Deleting
		if err := e.persist(); err != nil {
			return false, err
		}
		if err := e.clouds[r.Provider].Delete(ctx, m); err != nil {
			return false, err
		}
		r.DeleteRequested = t
		return false, nil
	}
	if !r.DeleteRequested.IsZero() {
		t = r.DeleteRequested
	}
	cost := charge(r.Created, t, r.Rate)
	e.History = append(e.History, Receipt{r.Name, r.Type, r.Window, r.Provider, r.Created, t, cost})
	if r.Period {
		e.Closing = append(e.Closing, r.period())
	}
	e.announce(fmt.Sprintf("Runner retiré · %s · %.2f € estimés", r.Name, float64(cost)/1e6))
	return true, nil
}
func (e *Engine) Tick(ctx context.Context, t time.Time) error {
	e.Now = t
	e.Warning = ""
	e.Decision = ""
	err := e.step(ctx)
	if err != nil {
		slog.Error("reconcile", "error", err)
		e.Warning = "Synchronisation incomplète. Consultez les journaux avant tout ajout."
	}
	return e.persist()
}

// refreshPrices fails only for the provider of the window: another one is just not offered for a manual runner.
func (e *Engine) refreshPrices(ctx context.Context) error {
	e.Prices = map[string]map[string]int64{}
	var failed error
	for provider, c := range e.clouds {
		call, cancel := context.WithTimeout(ctx, providerTimeout)
		prices, err := c.Prices(call)
		cancel()
		if err == nil {
			e.Prices[provider] = prices
		} else if provider == e.Provider {
			failed = err
		} else {
			slog.Warn("prices unavailable", "provider", provider, "error", err)
		}
	}
	return failed
}
func (e *Engine) step(ctx context.Context) error {
	t := e.Now
	q, qerr := e.forge.Queue(ctx)
	e.Queue = q
	e.QueueAt = time.Time{}
	if qerr == nil {
		e.QueueAt = t
	}
	perr := e.refreshPrices(ctx)
	var problems error
	if e.Mode != "observe" {
		js, err := e.forge.Runners(ctx)
		if err != nil {
			return err
		}
		machines := map[string]driver.Machine{}
		unlisted := map[string]error{}
		for provider, c := range e.clouds {
			call, cancel := context.WithTimeout(ctx, providerTimeout)
			ms, err := c.List(call)
			cancel()
			if err != nil {
				unlisted[provider] = err
				slog.Warn("servers unavailable", "provider", provider, "error", err)
			}
			for _, m := range ms {
				// UpCloud allows two servers with one title, such as a clone made by hand.
				if _, twin := machines[m.Name]; twin {
					problems = errors.Join(problems, fmt.Errorf("several servers named %s, inspect provider", m.Name))
				}
				machines[m.Name] = m
			}
		}
		// An outage matters for the window, and below for each runner it hides.
		problems = errors.Join(problems, unlisted[e.Provider])
		jobs := map[string]driver.Runner{}
		for _, j := range js {
			jobs[j.Name] = j
		}
		for i := len(e.Active) - 1; i >= 0; i-- {
			name := e.Active[i].Name
			// A machine its provider cannot list is unknown, not gone.
			if err := unlisted[e.Active[i].Provider]; err != nil {
				problems = errors.Join(problems, err)
				continue
			}
			done, err := e.reconcile(ctx, &e.Active[i], machines[name], jobs[name], qerr == nil)
			delete(machines, name)
			if errors.Is(err, driver.ErrReservedRunner) {
				e.Decision = "Un runner temporaire reste inscrit et facturé pour préserver la CI."
				switch jobs[name].State {
				case "online", "idle":
					e.Active[i].Phase = Idle
				case "busy":
					e.Active[i].Phase = Busy
				default:
					e.Active[i].Phase = Offline
				}
				continue
			}
			problems = errors.Join(problems, err)
			if done {
				e.Active = slices.Delete(e.Active, i, i+1)
			}
		}
		if len(machines) > 0 {
			problems = errors.Join(problems, errors.New("untracked owned server, inspect provider"))
		}
		for i := len(e.Closing) - 1; i >= 0; i-- {
			if err := e.forge.Close(ctx, e.Closing[i]); err == nil {
				e.Closing = slices.Delete(e.Closing, i, i+1)
			} else {
				problems = errors.Join(problems, err)
			}
		}
	}
	if err := errors.Join(problems, qerr, perr); err != nil {
		return err
	}
	w := e.Window
	if !e.BlockedSince.IsZero() {
		if q.Count > 0 && !t.Add(-time.Duration(q.OldestSeconds)*time.Second).After(e.BlockedSince.Add(30*time.Second)) {
			e.Decision = "Un runner est resté libre malgré la file. Vérifiez les labels avant un ajout manuel."
			return nil
		}
		e.BlockedSince = time.Time{}
	}
	if q.Count == 0 || q.OldestSeconds < w.Wait*60 {
		e.Requested = false
		return nil
	}
	if !e.open(t) {
		if !e.Requested && len(e.Active) < w.Limit {
			e.announce("File en attente · confirmez un ajout ou ouvrez une fenêtre.")
			e.Requested = true
		}
		return nil
	}
	if w.End.Sub(t) < time.Minute {
		return nil
	}
	if t.Sub(e.LastAdd) < time.Duration(w.Cooldown)*time.Minute {
		return nil
	}
	for _, r := range e.Active {
		if r.Phase == Starting || r.Phase == Pending || r.Phase == Idle {
			return nil
		}
	}
	if err := e.allow(t, e.Prices[e.Provider][w.Type], false); err != nil {
		e.Decision = err.Error()
		return nil
	}
	if e.Mode == "observe" {
		e.Decision = "Simulation · ajout conseillé de " + w.Type
		if !e.Requested {
			e.log(t, e.Decision)
			e.Requested = true
		}
		return nil
	}
	return e.launch(ctx, e.Provider, w.Type, 0)
}
