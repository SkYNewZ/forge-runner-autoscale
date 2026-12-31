package control

import (
	"context"
	"forge-runner-autoscale/internal/driver"
	"time"
)

func Example(t time.Time) *Engine {
	d := &driver.Demo{FinishOnDrain: true, Waiting: driver.Queue{Count: 3, OldestSeconds: 132}}
	e, _ := New("demo", "", d, d, nil)
	e.Activity = &driver.Activity{Repos: []string{"demo/api", "demo/web"}, Queued: []driver.Job{{Repo: "demo/api", Name: "Tests Go"}, {Repo: "demo/web", Name: "Interface"}, {Repo: "demo/web", Name: "Lint"}}, Running: 2, Completed: 64, MedianSeconds: 43, P90Seconds: 154, Updated: t}
	e.Window.ID = "sample"
	e.Window.Start = t.Add(-4 * time.Hour)
	e.Window.End = t.Add(6 * time.Hour)
	e.Window.Limit = 3
	e.log(e.Window.Start, "Ouverture de la fenêtre")
	for i, name := range []string{"fra-648e75d4b8c2f010", "fra-a21d4f353c278faa"} {
		m, _ := d.Create(context.Background(), name, "cpx42", "")
		m.Created = t.Add(-time.Duration(124-78*i) * time.Minute)
		d.Machines[i] = m
		if i == 0 {
			d.Jobs[i].State = "busy"
		}
		e.Active = append(e.Active, Lease{Machine: m, Window: "sample", Rate: 114500, Phase: Starting, Deadline: e.Window.End})
	}
	e.History = []Receipt{{"fra-c941ff92ee67403a", "cpx32", "sample", t.Add(-225 * time.Minute), t.Add(-111 * time.Minute), 130000}, {"fra-2587c1ed3e063f27", "cpx42", "previous", t.Add(-20 * time.Hour), t.Add(-13 * time.Hour), 801500}}
	return e
}
