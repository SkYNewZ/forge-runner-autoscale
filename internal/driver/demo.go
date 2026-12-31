package driver

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"
)

type Demo struct {
	Machines      []Machine
	Jobs          []Runner
	Waiting       Queue
	FinishOnDrain bool
	Rates         map[string]int64
	Forge         *Demo // where new machines register, itself when nil
}

func (d *Demo) Prices(context.Context) (map[string]int64, error) {
	if d.Rates != nil {
		return d.Rates, nil
	}
	return map[string]int64{"cpx32": 65000, "cpx42": 114500, "cpx52": 202500}, nil
}
func (d *Demo) List(context.Context) ([]Machine, error) { return d.Machines, nil }
func (d *Demo) Create(_ context.Context, name, kind, _ string) (Machine, error) {
	n := time.Now()
	m := Machine{strconv.FormatInt(n.UnixNano(), 10), name, kind, n}
	d.Machines = append(d.Machines, m)
	f := cmp.Or(d.Forge, d)
	f.Jobs = append(f.Jobs, Runner{n.UnixNano(), name, "online", false})
	return m, nil
}
func (d *Demo) Delete(_ context.Context, m Machine) error {
	d.Machines = slices.DeleteFunc(d.Machines, func(a Machine) bool { return a.ID == m.ID })
	return nil
}
func (d *Demo) Queue(context.Context) (Queue, error)             { return d.Waiting, nil }
func (d *Demo) Runners(context.Context) ([]Runner, error)        { return d.Jobs, nil }
func (d *Demo) UserData(context.Context, string) (string, error) { return "", nil }
func (d *Demo) Maintain(_ context.Context, target Runner) error {
	id := target.ID
	for i, r := range d.Jobs {
		if r.ID == id {
			d.Jobs[i].Maintenance = true
			if d.FinishOnDrain {
				d.Jobs[i].State = "online"
			}
		}
	}
	return nil
}
func (d *Demo) Remove(_ context.Context, target Runner) error {
	id := target.ID
	d.Jobs = slices.DeleteFunc(d.Jobs, func(a Runner) bool { return a.ID == id })
	return nil
}
func (d *Demo) Open(context.Context, string, string, int64) error { return nil }
func (d *Demo) Close(context.Context, string) error               { return nil }
