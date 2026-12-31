# Forge Runner Autoscale

**Give your CI queue extra runners for the night.** Choose an end time, a machine type and a budget. When jobs wait too long, the controller starts temporary Linux runners on Hetzner Cloud or UpCloud. At closing time, it lets running jobs finish before deleting their servers.

[Try the demo](#try-the-demo) · [Deploy on ARM64](deploy/README.md) · [Forge API](docs/forge.md) · [Hetzner settings](docs/hetzner.md) · [UpCloud settings](docs/upcloud.md)

![Demo dashboard showing four queued jobs, two active runners, the scaling window and estimated costs](docs/dashboard.png)

## Try the demo

With Go 1.27.4 or later and Make installed, run:

```sh
git clone https://github.com/SkYNewZ/forge-runner-autoscale.git
cd forge-runner-autoscale
make demo
```

Open [localhost:8080](http://127.0.0.1:8080). The French dashboard uses simulated jobs and servers. No account, credentials or cloud charges. Restart the demo to reset it.

## Choose how to scale

- **Open a window** to add capacity automatically. Set a queue wait threshold, a runner limit and an hourly price ceiling.
- **Start one runner** for 1 minute to 24 hours. Its timer and cost are independent of the window. Capacity and price limits still apply.
- **Track spending** per runner, even after deletion. Optional Pushover alerts cover waiting jobs, starts and removals.

## Run it for real

The Go binary includes the dashboard. The [deployment guide (French)](deploy/README.md) uses Docker Compose on a Raspberry Pi with private HTTPS through Tailscale. You need a compatible [Forge runner automation API](docs/forge.md), its bootstrap script and a [Hetzner Cloud project](docs/hetzner.md) or an [UpCloud account](docs/upcloud.md). Start in `observe` mode to preview decisions before switching to `live`.

> [!IMPORTANT]
> The window budget limits new launches. Jobs can run past closing time, and each started hour counts toward the estimate. By default, the last temporary runner stays registered and billable to protect queued jobs. Only set `FORGE_PERMANENT_RUNNER_GUARANTEED=true` if a permanent runner always remains registered.

## License

[MIT](LICENSE) · Instrument Sans is distributed under the [SIL Open Font License](internal/web/OFL.txt).
