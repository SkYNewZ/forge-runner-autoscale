package driver

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestActionsSnapshot(t *testing.T) {
	const base = "GET /api/v3/repos/team/app/actions/runs"
	f, got := fakeForge(t, map[string]string{
		base + "?per_page=20": `200 {"workflow_runs":[{"id":11},{"id":12}]}`,
		base + "/11/jobs?per_page=100&page=1": `200 {"jobs":[
 {"id":1,"name":"Tests","status":"queued","started_at":null},
 {"id":2,"status":"in_progress"},
 {"id":3,"status":"completed","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:00:51Z"},
 {"id":4,"status":"completed","started_at":null,"completed_at":"2026-01-01T10:01:00Z"}]}`,
		base + "/12/jobs?per_page=100&page=1": `200 {"jobs":[
 {"id":5,"status":"completed","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:00:09Z"},
 {"id":6,"status":"completed","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T09:00:00Z"}]}`,
	})
	a, err := NewActions(f.host, "readonly", "team/app, team/app")
	require.NoError(t, err)
	a.api.client.Transport = f.client.Transport
	s, err := a.Snapshot(t.Context())
	require.NoError(t, err)
	require.Equal(t, []Job{{"team/app", "Tests"}}, s.Queued)
	require.Equal(t, 1, s.Running)
	require.Equal(t, 2, s.Completed)
	require.Equal(t, 30.0, s.MedianSeconds)
	require.Equal(t, 51.0, s.P90Seconds)
	require.Len(t, *got, 3)
	for _, req := range *got {
		require.Equal(t, "Bearer readonly", req.auth)
		require.Equal(t, "GET", req.method)
	}
}

func TestActionsPaginationAndFailure(t *testing.T) {
	const base = "GET /api/v3/repos/team/app/actions/runs"
	var jobs []string
	for i := 1; i <= 100; i++ {
		jobs = append(jobs, fmt.Sprintf(`{"id":%d,"status":"queued"}`, i))
	}
	for _, last := range []string{`200 {"jobs":[{"id":101,"status":"in_progress"}]}`, "403 {}"} {
		f, _ := fakeForge(t, map[string]string{
			base + "?per_page=20":                `200 {"workflow_runs":[{"id":1}]}`,
			base + "/1/jobs?per_page=100&page=1": `200 {"total_count":101,"jobs":[` + strings.Join(jobs, ",") + `]}`,
			base + "/1/jobs?per_page=100&page=2": last,
		})
		a := Actions{api: f, repos: []string{"team/app"}}
		s, err := a.Snapshot(t.Context())
		if last == "403 {}" {
			require.Error(t, err)
			require.Empty(t, s.Queued)
			continue
		}
		require.NoError(t, err)
		require.Len(t, s.Queued, 100)
		require.Equal(t, 1, s.Running)
		require.Zero(t, s.Completed)
	}
}

func TestActionsConfiguration(t *testing.T) {
	a, err := NewActions("git.example", "", "")
	require.NoError(t, err)
	require.Nil(t, a)
	for _, repos := range []string{"", "../foo", "org/repo?foo", "org/repo/../../foo"} {
		_, err = NewActions("git.example", "readonly", repos)
		require.Error(t, err)
	}
}
