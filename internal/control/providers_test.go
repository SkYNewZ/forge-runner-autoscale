package control

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"forge-runner-autoscale/internal/driver"
	"github.com/stretchr/testify/require"
)

type flaky struct {
	*driver.Demo
	down bool
}

func (f *flaky) List(ctx context.Context) ([]driver.Machine, error) {
	if f.down {
		return nil, errors.New("down")
	}
	return f.Demo.List(ctx)
}

func (f *flaky) Prices(ctx context.Context) (map[string]int64, error) {
	if f.down {
		return nil, errors.New("down")
	}
	return f.Demo.Prices(ctx)
}

func twoClouds() (hetzner *driver.Demo, up *flaky, clouds map[string]driver.Cloud) {
	hetzner = &driver.Demo{}
	up = &flaky{Demo: &driver.Demo{Forge: hetzner, Rates: map[string]int64{"starter": 50000}}}
	return hetzner, up, map[string]driver.Cloud{"hetzner": hetzner, "upcloud": up}
}

func TestManualProviderIsIndependentFromTheWindow(t *testing.T) {
	ctx, dir, now := t.Context(), t.TempDir(), time.Now()
	h, up, clouds := twoClouds()
	e, err := New("live", dir, "hetzner", clouds, h, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, now))
	add := Command{Action: "add", Minutes: 60, Settings: Settings{Type: "starter"}, Quote: 50000}
	for _, p := range []string{"", "other", "hetzner"} {
		add.Provider = p
		require.Error(t, e.Apply(ctx, now, add))
	}
	add.Provider = "upcloud"
	require.NoError(t, e.Apply(ctx, now, add))
	require.Len(t, up.Machines, 1)
	require.NoError(t, e.Apply(ctx, now, Command{Action: "window", Revision: e.Revision, Settings: e.Window.Settings, End: now.Add(3 * time.Hour)}))
	h.Waiting = driver.Queue{Count: 2, OldestSeconds: 600}
	h.Jobs[0].State = "busy"
	require.NoError(t, e.Tick(ctx, now.Add(11*time.Minute)))
	require.Empty(t, e.Warning)
	require.Len(t, h.Machines, 1, "the window uses PROVIDER")
	require.Len(t, up.Machines, 1)

	_, err = New("live", dir, "hetzner", only(h), h, nil)
	require.ErrorContains(t, err, "still active at upcloud")

	h.Waiting = driver.Queue{}
	h.Jobs[0].State = "online"
	for i := 60; i < 64; i++ {
		require.NoError(t, e.Tick(ctx, now.Add(time.Duration(i)*time.Minute)))
	}
	require.Empty(t, up.Machines)
	require.Equal(t, "upcloud", e.History[0].Provider)
}

func TestUnreachableProviderNeitherLosesNorBlocksRetirement(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	h, up, clouds := twoClouds()
	e, err := New("live", "", "hetzner", clouds, h, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, now))
	require.NoError(t, e.Apply(ctx, now, Command{Action: "add", Provider: "upcloud", Minutes: 600, Settings: Settings{Type: "starter"}, Quote: 50000}))
	require.NoError(t, e.Apply(ctx, now, Command{Action: "add", Provider: "hetzner", Revision: e.Revision, Minutes: 1, Settings: Settings{Type: "cpx42"}, Quote: 114500}))
	up.down = true
	for i := 1; i < 6; i++ {
		require.NoError(t, e.Tick(ctx, now.Add(time.Duration(i)*time.Minute)))
	}
	require.NotEmpty(t, e.Warning)
	require.Empty(t, h.Machines, "Hetzner still retires its runner")
	require.Len(t, e.Active, 1)
	require.Equal(t, "upcloud", e.Active[0].Provider)
	require.NotEqual(t, Draining, e.Active[0].Phase)
}

func TestStateSavedBeforeProviders(t *testing.T) {
	dir := t.TempDir()
	h, _, clouds := twoClouds()
	e, err := New("live", dir, "hetzner", clouds, h, nil)
	require.NoError(t, err)
	m, _ := h.Create(t.Context(), "fra-0123456789abcdef", "cpx42", "")
	e.Active = []Lease{{Machine: m, Phase: Idle, Rate: 114500, Deadline: m.Created.Add(time.Hour)}}
	e.History = []Receipt{{Name: "fra-fedcba9876543210", Cost: 1}}
	require.NoError(t, e.persist())
	e, err = New("live", dir, "upcloud", clouds, h, nil)
	require.NoError(t, err)
	require.Equal(t, "hetzner", e.History[0].Provider)
	require.Equal(t, "hcloud-"+m.ID, e.Active[0].period())
	require.NoError(t, e.Tick(t.Context(), m.Created.Add(time.Minute)))
	require.Empty(t, e.Warning)
}

func TestIdleProviderOutageDoesNotBlockTheOther(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	h, up, clouds := twoClouds()
	up.down = true
	e, err := New("live", "", "hetzner", clouds, h, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, now))
	require.Empty(t, e.Warning)
	require.NoError(t, e.Apply(ctx, now, Command{Action: "window", Settings: e.Window.Settings, End: now.Add(3 * time.Hour)}))
	h.Waiting = driver.Queue{Count: 2, OldestSeconds: 600}
	require.NoError(t, e.Tick(ctx, now))
	require.Len(t, h.Machines, 1)
}

type silent struct{ *driver.Demo }

func (silent) Prices(ctx context.Context) (map[string]int64, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (silent) List(ctx context.Context) ([]driver.Machine, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSilentProviderDoesNotBlockRetirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, up, clouds := twoClouds()
		e, err := New("live", "", "hetzner", clouds, h, nil)
		require.NoError(t, err)
		tick := func() {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
			defer cancel()
			require.NoError(t, e.Tick(ctx, time.Now()))
			time.Sleep(time.Minute)
		}
		tick()
		require.NoError(t, e.Apply(t.Context(), time.Now(), Command{Action: "add", Provider: "upcloud", Minutes: 1, Settings: Settings{Type: "starter"}, Quote: 50000}))
		clouds["hetzner"] = silent{h}
		for range 5 {
			tick()
		}
		require.Empty(t, up.Machines)
	})
}

func TestClonedServerIsReported(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	h, up, clouds := twoClouds()
	e, err := New("live", "", "hetzner", clouds, h, nil)
	require.NoError(t, err)
	require.NoError(t, e.Tick(ctx, now))
	require.NoError(t, e.Apply(ctx, now, Command{Action: "add", Provider: "upcloud", Minutes: 600, Settings: Settings{Type: "starter"}, Quote: 50000}))
	clone := up.Machines[0]
	clone.ID = "clone"
	up.Machines = append([]driver.Machine{clone}, up.Machines...)
	require.NoError(t, e.Tick(ctx, now.Add(time.Minute)))
	require.NotEmpty(t, e.Warning)
}
