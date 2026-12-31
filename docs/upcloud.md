# UpCloud driver

`driver.NewUpCloud()` reads its settings from the environment and fails at startup if one is missing or invalid.

| Variable | Required | Example | Meaning |
|---|---|---|---|
| `UPCLOUD_TOKEN` | yes | — | API token, sent only to `api.upcloud.com`; redirects are refused. Give it an expiry date and renew it before then. |
| `UPCLOUD_ZONE` | yes | `fi-hel1` | Zone for every server and for prices. |
| `UPCLOUD_OWNER` | yes | `home-forge` | Value of the `forge-runner-autoscale/owner` label. Only servers with this label and a `fra-<16 hex>` name are listed or deleted. |
| `UPCLOUD_PLANS` | yes | `STARTER-4xCPU-16GB` | Comma-separated allowed plans. The plan must include a disk. |
| `UPCLOUD_SSH_KEY` | yes | `ssh-ed25519 AAAA… ops` | Public key itself, required by UpCloud's cloud-init templates. |
| `UPCLOUD_VAT_PERCENT` | yes | `20` | VAT added to UpCloud's net prices, since every limit of the application is VAT included. |
| `UPCLOUD_TEMPLATE` | no | — | Storage UUID of the image, default Ubuntu Server 24.04 LTS (x86). |

## Behaviour

- **Prices**: live from `GET /price`, in cents, for the allowed plans in the zone, plus VAT, in microeuros, rounded up. The plan includes its disk and one IPv4. The account must be billed in euros: the API does not name the currency.
- **List**: servers selected by the owner label, then rechecked client-side for label and name.
- **Create**: public IPv4 only, no backup, no password. The request is never retried, and the engine finds a server whose answer was lost by its name.
- **Inbound traffic**: the user data first installs a filter on the machine that drops every new inbound connection, SSH included, and the runner starts only if that succeeds. A systemd unit restores it before the network at each boot, and Docker does not start without it. UpCloud's public firewall is not used: it is stateless and would drop DNS replies. Until cloud-init runs on the first boot, SSH accepts the key only. Debug through the UpCloud console.
- **Delete**: a running server is stopped, then deleted with its disk on a later call. The engine calls `Delete` every minute until the server is gone. A stopped server is still billed.

A free trial account is limited to 2 cores and 4 GB of memory.
