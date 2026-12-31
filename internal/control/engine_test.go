package control

import (
	"context"
	"testing"
	"time"

	"forge-runner-autoscale/internal/driver"
	"github.com/stretchr/testify/require"
)

func only(c driver.Cloud) map[string]driver.Cloud { return map[string]driver.Cloud{"hetzner": c} }

func TestNight(t *testing.T) {
	ctx := context.Background()
	d := &driver.Demo{Waiting: driver.Queue{Count: 7, OldestSeconds: 300}}
	dir := t.TempDir()
	var messages []string
	notify := func(m string) { messages = append(messages, m) }
	e, err := New("live", dir, "hetzner", only(d), d, notify)
	require.NoError(t, err)
	start := time.Now()
	tick := func(delta time.Duration) { require.NoError(t, e.Tick(ctx, start.Add(delta))) }
	tick(0)
	tick(time.Minute)
	require.Empty(t, d.Machines)
	require.Len(t, messages, 1)
	require.NoError(t, e.Apply(ctx, start, Command{Action: "window", Settings: e.Window.Settings, End: start.Add(6 * time.Hour)}))
	d.Waiting.OldestSeconds = 299
	tick(0)
	require.Empty(t, d.Machines)
	d.Waiting.OldestSeconds = 300
	tick(0)
	require.Len(t, d.Machines, 1)
	d.Jobs[0].State = "busy"
	e, err = New("live", dir, "hetzner", only(d), d, notify)
	require.NoError(t, err)
	tick(9 * time.Minute)
	require.Len(t, d.Machines, 1)
	tick(10 * time.Minute)
	require.Len(t, d.Machines, 2)
	tick(20 * time.Minute)
	require.Len(t, d.Machines, 2)
	require.Len(t, messages, 3)
	require.NoError(t, e.Apply(ctx, start.Add(21*time.Minute), Command{Action: "stop", Revision: e.Revision}))
	d.Waiting = driver.Queue{}
	tick(22 * time.Minute)
	require.True(t, d.Jobs[0].Maintenance)
	tick(23 * time.Minute)
	tick(24 * time.Minute)
	tick(25 * time.Minute)
	require.Len(t, d.Machines, 1)
	require.Len(t, e.History, 1)
	d.Jobs[0].State = "online"
	tick(26 * time.Minute)
	tick(27 * time.Minute)
	tick(28 * time.Minute)
	require.Empty(t, d.Machines)
	require.Empty(t, d.Jobs)
	require.Empty(t, e.Active)
	require.Len(t, messages, 5)
	e, err = New("live", dir, "hetzner", only(d), d, notify)
	require.NoError(t, err)
	require.Len(t, e.History, 2)
	require.Equal(t, int64(229000), e.reserved())
}

func TestProtectedRunners(t *testing.T) {
	for _, name := range []string{"permanent-linux", "fra-not-managed", "someone-else"} {
		t.Run(name, func(t *testing.T) {
			d := &driver.Demo{}
			ctx := context.Background()
			m, _ := d.Create(ctx, name, "cpx42", "")
			e, _ := New("live", "", "hetzner", only(d), d, nil)
			e.Active = []Lease{{Provider: "hetzner", Machine: m, Phase: Draining, Rate: 10000}}
			for i := range 5 {
				require.NoError(t, e.Tick(ctx, time.Now().Add(time.Duration(i)*time.Hour)))
			}
			require.Len(t, d.Jobs, 1)
			require.False(t, d.Jobs[0].Maintenance)
			require.Len(t, d.Machines, 1)
			require.NotEmpty(t, e.Warning)
		})
	}
}

func TestManualAndBudget(t *testing.T) {
	d := &driver.Demo{}
	ctx := context.Background()
	e, _ := New("live", "", "hetzner", only(d), d, nil)
	now := time.Now()
	require.NoError(t, e.Tick(ctx, now))
	add := Command{Action: "add", Provider: "hetzner", Minutes: 120, Settings: e.Window.Settings, Quote: 114500}
	require.NoError(t, e.Apply(ctx, now, add))
	require.Equal(t, now.Add(2*time.Hour), e.Active[0].Deadline)
	require.Error(t, e.Apply(ctx, now, add))
	cfg := e.Window.Settings
	cfg.Budget = 200000
	require.NoError(t, e.Apply(ctx, now, Command{Action: "window", Revision: e.Revision, Settings: cfg, End: now.Add(2 * time.Hour)}))
	add.Revision = e.Revision
	require.ErrorContains(t, e.allow(now, add.Quote, false), "Budget")
	add.Type = "cpx52"
	add.Quote = 202500
	require.ErrorContains(t, e.Apply(ctx, now, add), "Tarif")
	add.Type, add.Quote = "cpx42", 114500
	require.NoError(t, e.Apply(ctx, now, add))
	require.Zero(t, e.reserved())
	require.Len(t, d.Machines, 2)
	add.Revision = e.Revision
	require.ErrorContains(t, e.Apply(ctx, now, add), "maximal")
}

func TestTimedManualRunner(t *testing.T) {
	ctx, dir, now := context.Background(), t.TempDir(), time.Now()
	d := &driver.Demo{}
	e, err := New("live", dir, "hetzner", only(d), d, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, now))
	require.NoError(t, e.Apply(ctx, now, Command{Action: "window", Settings: e.Window.Settings, End: now.Add(time.Hour)}))
	add := Command{Action: "add", Provider: "hetzner", Revision: e.Revision, Settings: e.Window.Settings, Quote: 114500}
	for _, minutes := range []int{-1, 0, 1441} {
		add.Minutes = minutes
		require.ErrorContains(t, e.Apply(ctx, now, add), "durée")
	}
	add.Minutes = 90
	require.NoError(t, e.Apply(ctx, now, add))
	tick := func(minute int) { require.NoError(t, e.Tick(ctx, now.Add(time.Duration(minute)*time.Minute))) }
	tick(1)
	e, err = New("live", dir, "hetzner", only(d), d, nil)
	require.NoError(t, err)
	tick(56)
	tick(61)
	require.False(t, d.Jobs[0].Maintenance)
	d.Jobs[0].State = "busy"
	tick(89)
	require.False(t, d.Jobs[0].Maintenance)
	tick(90)
	require.True(t, d.Jobs[0].Maintenance)
	tick(91)
	require.Len(t, d.Jobs, 1)
	d.Jobs[0].State = "online"
	tick(92)
	require.Empty(t, d.Jobs)
	require.Len(t, d.Machines, 1)
	tick(93)
	require.Empty(t, d.Machines)
	tick(94)
	require.Len(t, e.History, 1)
	require.Equal(t, int64(229000), e.History[0].Cost)
	require.Zero(t, e.reserved())
}

func TestIdleBeforeNextHourAndMissingBusyRunner(t *testing.T) {
	ctx := context.Background()
	d := &driver.Demo{}
	e, _ := New("live", "", "hetzner", only(d), d, nil)
	m, _ := d.Create(ctx, "fra-0123456789abcdef", "cpx42", "")
	e.Active = []Lease{{Provider: "hetzner", Machine: m, Window: "auto", Phase: Starting, Rate: 114500, Deadline: m.Created.Add(2 * time.Hour)}}
	tick := func(minute int) { require.NoError(t, e.Tick(ctx, m.Created.Add(time.Duration(minute)*time.Minute))) }
	d.Jobs[0].State = "busy"
	tick(1)
	jobs := d.Jobs
	d.Jobs = nil
	tick(20)
	require.NotEmpty(t, e.Warning)
	require.Len(t, d.Machines, 1)
	d.Jobs = jobs
	d.Jobs[0].State = "online"
	tick(30)
	tick(54)
	require.False(t, d.Jobs[0].Maintenance)
	tick(55)
	require.True(t, d.Jobs[0].Maintenance)
	tick(56)
	tick(57)
	tick(61)
	require.Len(t, e.History, 1)
	require.Equal(t, int64(114500), e.History[0].Cost)
}

func TestObserveNeverCreates(t *testing.T) {
	d := &driver.Demo{Waiting: driver.Queue{Count: 4, OldestSeconds: 700}}
	e, _ := New("observe", "", "hetzner", only(d), d, nil)
	ctx := context.Background()
	now := time.Now()
	require.NoError(t, e.Tick(ctx, now))
	require.NoError(t, e.Apply(ctx, now, Command{Action: "window", Settings: e.Window.Settings, End: now.Add(time.Hour)}))
	require.NoError(t, e.Tick(ctx, now))
	require.Contains(t, e.Decision, "Simulation")
	require.Empty(t, d.Machines)
	require.Error(t, e.Apply(ctx, now, Command{Action: "add", Provider: "hetzner", Revision: e.Revision, Minutes: 120, Settings: e.Window.Settings, Quote: 114500}))
}

func TestRecoverAfterCreateResponseLost(t *testing.T) {
	ctx := context.Background()
	d := &driver.Demo{Waiting: driver.Queue{Count: 6, OldestSeconds: 420}}
	m, _ := d.Create(ctx, "fra-abcdef0123456789", "cpx42", "")
	dir := t.TempDir()
	e, err := New("live", dir, "hetzner", only(d), d, nil)
	require.NoError(t, err)
	e.Window.ID = "recovery"
	e.Window.Start = m.Created
	e.Window.End = m.Created.Add(time.Hour)
	e.Active = []Lease{{Provider: "hetzner", Machine: driver.Machine{Type: m.Type, Name: m.Name, Created: m.Created}, Window: e.Window.ID, Phase: Pending, Rate: 114500, Deadline: e.Window.End}}
	require.NoError(t, e.persist())
	e, err = New("live", dir, "hetzner", only(d), d, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, m.Created.Add(time.Minute)))
	require.Equal(t, m.ID, e.Active[0].ID)
	require.Len(t, d.Machines, 1)
	require.True(t, e.Active[0].Registered)
}

func TestNoSpendingAfterFailedSave(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	d := &driver.Demo{Waiting: driver.Queue{Count: 7, OldestSeconds: 600}}
	e, _ := New("live", "", "hetzner", only(d), d, nil)
	require.NoError(t, e.refreshPrices(ctx))
	e.path = t.TempDir() + "/missing/live.json"
	require.Error(t, e.Apply(ctx, now, Command{Action: "window", Settings: e.Window.Settings, End: now.Add(time.Hour)}))
	require.False(t, e.open(now))
	require.Error(t, e.Tick(ctx, now))
	require.Empty(t, d.Machines)
}

type delayedRemoval struct {
	*driver.Demo
	requests int
}

func (d *delayedRemoval) Remove(context.Context, driver.Runner) error { d.requests++; return nil }

func TestRemovalAcknowledgmentDoesNotEndJob(t *testing.T) {
	ctx := t.Context()
	d := &delayedRemoval{Demo: &driver.Demo{}}
	m, _ := d.Create(ctx, "fra-fedcba9876543210", "cpx42", "")
	e, _ := New("live", "", "hetzner", only(d), d, nil)
	e.Active = []Lease{{Provider: "hetzner", Machine: m, Rate: 100000, Registered: true, Phase: Draining, Deadline: m.Created}}
	tick := func(i int) { require.NoError(t, e.Tick(ctx, m.Created.Add(time.Duration(i)*time.Minute))) }
	tick(1)
	tick(2)
	require.Equal(t, 1, d.requests)
	d.Jobs[0].State = "busy"
	tick(3)
	tick(4)
	require.Len(t, d.Machines, 1)
	require.Equal(t, 1, d.requests)
	d.Jobs = nil
	tick(5)
	require.Empty(t, d.Machines)
}

func TestUnmatchedQueueDoesNotCycleMachines(t *testing.T) {
	d := &driver.Demo{}
	m, _ := d.Create(t.Context(), "fra-fedcba9876543210", "cpx42", "")
	e, _ := New("live", "", "hetzner", only(d), d, nil)
	e.Window.ID = "night"
	e.Window.Start = m.Created
	e.Window.End = m.Created.Add(5 * time.Hour)
	e.Active = []Lease{{Provider: "hetzner", Machine: m, Window: e.Window.ID, Rate: 100000, Phase: Starting, Deadline: e.Window.End}}
	for _, i := range []int{1, 55, 56, 57, 58, 77} {
		d.Waiting = driver.Queue{Count: 1, OldestSeconds: i * 60}
		require.NoError(t, e.Tick(t.Context(), m.Created.Add(time.Duration(i)*time.Minute)))
	}
	require.Empty(t, d.Machines)
	require.Contains(t, e.Decision, "labels")
	d.Waiting.OldestSeconds = 420
	require.NoError(t, e.Tick(t.Context(), m.Created.Add(95*time.Minute)))
	require.Len(t, d.Machines, 1)
}

type unavailableQueue struct{ *driver.Demo }

func (d unavailableQueue) Queue(context.Context) (driver.Queue, error) {
	return driver.Queue{}, context.DeadlineExceeded
}

func TestQueueFreshness(t *testing.T) {
	d := &driver.Demo{}
	e, _ := New("observe", "", "hetzner", only(d), d, nil)
	now := time.Now()
	require.NoError(t, e.Tick(t.Context(), now))
	require.Equal(t, now, e.QueueAt)
	require.Zero(t, e.Queue.Count)
	e.forge = unavailableQueue{d}
	require.NoError(t, e.Tick(t.Context(), now.Add(time.Minute)))
	require.True(t, e.QueueAt.IsZero())
	require.NotEmpty(t, e.Warning)
}

func TestOneMinuteRunnerFirstSeenAtDeadline(t *testing.T) {
	d := &driver.Demo{}
	e, err := New("live", "", "hetzner", only(d), d, nil)
	require.NoError(t, err)
	now := time.Now()
	require.NoError(t, e.Tick(t.Context(), now))
	require.NoError(t, e.Apply(t.Context(), now, Command{Action: "add", Provider: "hetzner", Minutes: 1, Settings: e.Window.Settings, Quote: 114500}))
	for i := 1; i <= 4; i++ {
		require.NoError(t, e.Tick(t.Context(), now.Add(time.Duration(i)*time.Minute)))
		if i == 1 {
			require.True(t, e.Active[0].Period)
			require.True(t, d.Jobs[0].Maintenance)
		}
	}
	require.Empty(t, d.Machines)
	require.Len(t, e.History, 1)
	require.Equal(t, int64(114500), e.History[0].Cost)
}
