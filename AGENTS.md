# AGENTS.md

Semi-automatic autoscaler for the forge's CI runners: it watches the forge job queue and, inside a window the admin opens by hand, creates and deletes temporary Hetzner Cloud or UpCloud runners. Independent of the forge itself; runs on a Raspberry Pi (ARM64) behind its own Tailscale node.

If `.local/SESSION.md` exists, read it for private operator context. Keep it out of commits, build contexts and public messages.

## Commands

- `make verify`: `go vet ./...`, `go test ./...`, and a `CGO_ENABLED=0 GOOS=linux GOARCH=arm64` build of `./cmd/autoscale`. Run it before handing work back.
- `go test ./internal/driver/...`: driver tests only.
- `docker compose config --quiet`: validates `compose.yaml` (needs the env files named in it, or `AUTOSCALE_ENV_FILE` / `TAILSCALE_ENV_FILE` / `BOOTSTRAP_SCRIPT_FILE` pointing at stand-ins).
- `docker buildx build --platform linux/arm64 .`: builds the production image.

## Layout

- `cmd/autoscale`: entry point; embeds `internal/web` and serves it on `127.0.0.1:8080`.
- `internal/control`: decision engine, persisted state, admin commands.
- `internal/driver`: Forge API, Hetzner Cloud and UpCloud clients behind interfaces in `types.go`; `demo.go` holds fakes.
- `internal/web`: embedded UI assets.
- `deploy/`: Tailscale Serve config, env templates, operator guide (`deploy/README.md`, French).
- `docs/`: design notes.

## Rules that are easy to break

- Configuration comes only from environment variables, validated at startup; fail fast with a message naming the variable. The operator supplies the env file outside the repo: never commit real values, never add a `.env` to the tree.
- Local `make demo` uses isolated in-memory fakes. In production `RUN_MODE` is `observe` (never creates or deletes servers) or `live`. Every code path that spends money must check it.
- `PUBLIC_URL` is an exact `https://` origin and is mandatory; use it for origin/CSRF checks, never derive it from request headers.
- Authorization is the `Tailscale-User-Login` header set by Tailscale Serve, compared to `ADMIN_LOGIN`. This is only safe because the listener is bound to `127.0.0.1` inside the Tailscale container's network namespace. Do not bind to `0.0.0.0`, publish ports, or enable Funnel.
- `FORGE_BOOTSTRAP_FILE` (`/config/bootstrap.sh`, mounted read-only) is rejected if group- or world-writable.
- Forge HTTP clients refuse redirects so the token cannot leak to another host. Keep it that way.
- The binary must stay static (`CGO_ENABLED=0`): the runtime image is distroless with no shell, libc or package manager. CA certificates and zoneinfo come from that image.
- `DATA_DIR` (`/data`) is the only writable path; the root filesystem is read-only, plus a `/tmp` tmpfs.

## Conventions

- Go standard library first; check `go.mod` before adding a dependency.
- Code, comments and commits in English; one-line comments that give a reason, no docstrings.
- Conventional Commits.
- Keep hostnames, tailnet names, logins, IPs and tokens out of code, tests and docs; use `example.ts.net`-style placeholders.
