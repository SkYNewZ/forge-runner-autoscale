# Forge adapter

`driver.NewForge()` uses HTTPS and a dedicated bearer token for the Forge runner automation API.

## Configuration

| Variable | Required | Meaning |
|---|---|---|
| `FORGE_HOST` | yes | Forge host name, optionally with `:port`, e.g. `git.example.ts.net`. Always reached over HTTPS. |
| `FORGE_TOKEN` | yes | Automation token (page Runners). Sent only to `FORGE_HOST`; redirects are refused. |
| `FORGE_PERMANENT_RUNNER_GUARANTEED` | no | Set to `true` only if a manually registered runner always remains registered. Defaults to `false`. |
| `FORGE_BOOTSTRAP_FILE` | yes | Local, trusted copy of the forge's `src/actions/runner/bootstrap.sh`. Must be a regular file not writable by group or others. |
| `FORGE_REGISTRY_HOST` | yes | Registry host name that only the runner's relay can resolve, e.g. `registry.example.ts.net`. |

## Endpoints used

| Method | Path | Body | Expected answer |
|---|---|---|---|
| GET | `/queue` | — | `{"jobs": 2, "oldestSeconds": 600}` or `{"jobs": 0, "oldestSeconds": null}` |
| GET | `/runners` | — | `{"runners": [{"id", "name", "state", "maintenance"}], ...}` |
| POST | `/invitations` | `{"name"}` | `{"command", "missingKey"}` |
| PATCH | `/runners/{id}` | `{"maintenance": true}` | any 2xx |
| DELETE | `/runners/{id}` | — | any 2xx, 404 means already gone |
| PUT | `/periods/{id}` | `{"runner", "hourlyMicros"}` | any 2xx |
| POST | `/periods/{id}/stop` | — | any 2xx |

Paths are relative to `/_runner/automation`.

## Compatibility notes

- The count includes all labels, even macOS jobs. The adapter rejects malformed responses and never interprets them as an empty queue.
- **`maintenance` in `GET /runners`.** The adapter reads it as a boolean; a forge
  that omits it reports `false`, and `Remove` then refuses every runner (see below).
- **Runner states.** Removal requires online, idle or offline. Busy and leaving must wait.
- **Invitation command.** Only the two secrets in `printf '%s\n' 'tskey-…' '…' |` are read.
  The rest of the command is never run nor copied. The Tailscale key must match
  `tskey-[A-Za-z0-9-]+`, the second secret `[A-Za-z0-9._~:/+=-]+`; anything else is refused.
- **Bootstrap.** `@NAME@` becomes `forge` and `@HOST@` becomes `FORGE_HOST`, as in the script. The script
  reads the two secrets on stdin and takes the runner name as `$1`.

## User data

`UserData(name)` asks the forge for an invitation and returns a cloud-init bash script that:

1. starts in the background the registry workaround: it waits up to 10 minutes for the container
   `forge-runner-<FORGE_REGISTRY_HOST>`, then adds its address for the registry to `/etc/hosts` and to
   `/etc/cloud/templates/hosts.debian.tmpl` (cloud-init rewrites `/etc/hosts` at each boot);
2. pipes the two secrets into the bootstrap, embedded in base64, run as `bash -ceu <script> _ <name>`.

The user data holds single-use secrets: never log it. Runner names must match `[A-Za-z0-9._-]{1,64}`.

## Retirement

The automation list contains only script registrations. An empty list is valid. Never supply an administrator token. With a guaranteed manual registration, every temporary runner may be retired. Otherwise the lowest registered script ID is reserved, even after Stop. Offline and maintenance registrations count. Leaving runners do not. This guard assumes a single controller and cannot prevent concurrent external removals.

Maintain and Remove recheck the expected name and numeric ID. Remove requires maintenance and an online, idle or offline state. A 204 acknowledges the request only. Wait for disappearance from the automation list before deleting the VM. A missing known runner without acknowledged removal blocks machine deletion. Investigate before intervening.

## Cost periods

`Open(id, name, rate)` creates or replaces the period `id` (the full key, e.g. `hcloud-42`) for the runner
`name` at `rate` millionths of a euro per hour. `Close(id)` stops it; an unknown period is an error.
Period ids must match `[A-Za-z0-9._-]{1,128}`.

## Errors

Any non-2xx answer is an error carrying the method, path and status only: answer bodies are never shown,
since an invitation error could echo a secret.

## Optional execution statistics

Set both `FORGE_ACTIONS_REPOS` (comma-separated owner/repository names) and `FORGE_ACTIONS_TOKEN` (read-only access to Actions on those repositories). Do not use the automation token or an administrator credential. Without this configuration the global queue remains available.

Every minute a separate worker reads `GET /api/v3/repos/{owner}/{repo}/actions/runs?per_page=20` and the paginated `/{run_id}/jobs` under that route. It gives up after 45 seconds. If any request fails, the whole sample is marked unavailable. No job data is persisted. The queue endpoint alone drives scaling.

The sample counts queued and in-progress jobs and measures completed jobs with valid start and end timestamps. Median uses the midpoint for even samples. P90 uses nearest rank. Durations exclude time spent waiting. Jobs outside the selected repositories or their latest 20 runs can appear in the global queue count without appearing in the detailed list.
