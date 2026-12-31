package driver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Job struct{ Repo, Name string }
type Activity struct {
	Repos                     []string
	Queued                    []Job
	Running, Completed        int
	MedianSeconds, P90Seconds float64
	Updated                   time.Time
	Failed                    bool
}

type Actions struct {
	api   *forge
	repos []string
}

func NewActions(host, token, repos string) (*Actions, error) {
	if repos == "" && token == "" {
		return nil, nil
	}
	if token == "" || repos == "" || !hostRe.MatchString(host) {
		return nil, errors.New("set FORGE_ACTIONS_TOKEN and FORGE_ACTIONS_REPOS together")
	}
	valid := regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*/[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
	a := &Actions{api: &forge{base: "https://" + host, client: forgeClient(), actionsToken: token}}
	for _, repo := range strings.Split(repos, ",") {
		repo = strings.TrimSpace(repo)
		if !valid.MatchString(repo) {
			return nil, errors.New("FORGE_ACTIONS_REPOS must contain owner/repo names")
		}
		if !slices.Contains(a.repos, repo) {
			a.repos = append(a.repos, repo)
		}
	}
	return a, nil
}

type actionJob struct {
	ID           int64
	Name, Status string
	Start        time.Time `json:"started_at"`
	End          time.Time `json:"completed_at"`
}

func (a *Actions) Snapshot(ctx context.Context) (Activity, error) {
	result := Activity{Repos: a.repos}
	var durations []float64
	for _, repo := range a.repos {
		base := "/api/v3/repos/" + repo + "/actions/runs"
		var runs struct {
			Runs []struct{ ID int64 } `json:"workflow_runs"`
		}
		if err := a.api.call(ctx, "GET", base+"?per_page=20", nil, &runs); err != nil {
			return Activity{}, err
		}
		if runs.Runs == nil {
			return Activity{}, errors.New("missing workflow_runs")
		}
		seen := map[int64]bool{}
		for _, run := range runs.Runs[:min(len(runs.Runs), 20)] {
			if run.ID <= 0 {
				return Activity{}, errors.New("invalid run ID")
			}
			for page := 1; ; page++ {
				var data struct {
					Jobs  []actionJob
					Total *int `json:"total_count"`
				}
				path := fmt.Sprintf("%s/%d/jobs?per_page=100&page=%d", base, run.ID, page)
				if err := a.api.call(ctx, "GET", path, nil, &data); err != nil {
					return Activity{}, err
				}
				if data.Jobs == nil {
					return Activity{}, errors.New("missing jobs")
				}
				for _, j := range data.Jobs {
					if j.ID <= 0 || seen[j.ID] {
						return Activity{}, errors.New("invalid or duplicate job ID")
					}
					seen[j.ID] = true
					switch j.Status {
					case "queued":
						result.Queued = append(result.Queued, Job{repo, j.Name})
					case "in_progress":
						result.Running++
					case "completed":
						if !j.Start.IsZero() && !j.End.Before(j.Start) {
							durations = append(durations, j.End.Sub(j.Start).Seconds())
						}
					}
				}
				if len(data.Jobs) < 100 || data.Total != nil && page*100 >= *data.Total {
					break
				}
			}
		}
	}
	slices.Sort(durations)
	n := len(durations)
	result.Completed = n
	if n > 0 {
		result.MedianSeconds = (durations[(n-1)/2] + durations[n/2]) / 2
		result.P90Seconds = durations[(9*n-1)/10]
	}
	result.Updated = time.Now()
	return result, nil
}
