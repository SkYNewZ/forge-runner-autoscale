package control

import (
	"context"
	"encoding/json"
	"forge-runner-autoscale/internal/driver"
	"time"
)

const sample = `{"jobs":4,"oldestSeconds":340,"running":2,
"last24Hours":{"completed":64,"waitSeconds":{"median":18,"max":412},"runSeconds":{"median":43,"p90":154}},
"byOs":[
{"os":"linux","jobs":3,"oldestSeconds":132,"running":2,"last24Hours":{"completed":61,"waitSeconds":{"median":16,"max":305},"runSeconds":{"median":42,"p90":131}}},
{"os":"macos","jobs":1,"oldestSeconds":340,"running":0,"last24Hours":{"completed":3,"waitSeconds":{"median":95,"max":412},"runSeconds":{"median":310,"p90":480}}}],
"byLabels":[
{"labels":["arm64","macos"],"os":"macos","jobs":1,"oldestSeconds":340,"running":0,"last24Hours":{"completed":3,"waitSeconds":{"median":95,"max":412},"runSeconds":{"median":310,"p90":480}}},
{"labels":["ubuntu-latest"],"os":"linux","jobs":3,"oldestSeconds":132,"running":2,"last24Hours":{"completed":61,"waitSeconds":{"median":16,"max":305},"runSeconds":{"median":42,"p90":131}}}]}`

func Example(t time.Time) *Engine {
	var stats driver.Stats
	if err := json.Unmarshal([]byte(sample), &stats); err != nil {
		panic(err)
	}
	d := &driver.Demo{FinishOnDrain: true, Waiting: driver.Queue{Count: 3, OldestSeconds: 132, Stats: &stats}}
	up := &driver.Demo{Forge: d, Rates: map[string]int64{"STARTER-2xCPU-16GB": 42857, "STARTER-4xCPU-16GB": 50000}}
	e, _ := New("demo", "", "hetzner", map[string]driver.Cloud{"hetzner": d, "upcloud": up}, d, nil)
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
		e.Active = append(e.Active, Lease{Machine: m, Provider: "hetzner", Window: "sample", Rate: 114500, Phase: Starting, Deadline: e.Window.End})
	}
	e.History = []Receipt{{"fra-c941ff92ee67403a", "cpx32", "sample", "hetzner", t.Add(-225 * time.Minute), t.Add(-111 * time.Minute), 130000}, {"fra-2587c1ed3e063f27", "cpx42", "previous", "hetzner", t.Add(-20 * time.Hour), t.Add(-13 * time.Hour), 801500}}
	return e
}
