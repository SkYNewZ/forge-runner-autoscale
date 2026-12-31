package driver

import (
	"context"
	"encoding/json"
	"time"
)

type Machine struct {
	ID, Name, Type string
	Created        time.Time
}
type Cloud interface {
	Prices(context.Context) (map[string]int64, error)
	List(context.Context) ([]Machine, error)
	Create(ctx context.Context, name, kind, userData string) (Machine, error)
	Delete(ctx context.Context, m Machine) error
}
type Runner struct {
	ID          int64
	Name, State string
	Maintenance bool
}

// OldestSeconds stays raw to tell a missing field from the null of an empty queue.
type Load struct {
	OS            string
	Labels        []string
	Jobs          *int
	OldestSeconds json.RawMessage
	Running       int
	Last24Hours   *struct {
		Completed   int
		WaitSeconds struct{ Median, Max *int }
		RunSeconds  struct{ Median, P90 *int }
	}
}
type Stats struct {
	Load
	ByOS, ByLabels []Load
}

// Count and OldestSeconds drive scaling: Linux jobs only, or every job when the forge sends no Stats.
type Queue struct {
	Count, OldestSeconds int
	Stats                *Stats
}
type Forge interface {
	Queue(context.Context) (Queue, error)
	Runners(context.Context) ([]Runner, error)
	UserData(context.Context, string) (string, error)
	Maintain(context.Context, Runner) error
	Remove(context.Context, Runner) error
	Open(ctx context.Context, id, name string, rate int64) error
	Close(context.Context, string) error
}

func ManagedName(name string) bool {
	return machineName.MatchString(name)
}
