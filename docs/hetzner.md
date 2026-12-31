# Hetzner Cloud driver

`driver.NewHetzner()` reads its settings from the environment and fails at startup if one is missing or invalid.

| Variable | Required | Example | Meaning |
|---|---|---|---|
| `HCLOUD_TOKEN` | yes | — | Read/write API token of the Hetzner project. Keep it in a secret store. |
| `HETZNER_LOCATION` | yes | `fsn1` | Location for every server and for prices. |
| `HETZNER_OWNER` | yes | `home-forge` | Value of the `forge-runner-autoscale/owner` label. Only servers with this label and a `fra-<16 hex>` name are listed or deleted. |
| `HETZNER_SERVER_TYPES` | yes | `cpx32,cpx42` | Comma-separated allowed server types. Anything else is refused. |
| `HETZNER_FIREWALL` | yes | `forge-runners` | Firewall name or ID attached at creation. Create it beforehand; creation fails if it is missing. |
| `HETZNER_SSH_KEY` | yes | `ops` | SSH key name or ID installed at creation (also stops Hetzner from mailing a root password). |
| `HETZNER_IMAGE` | no | `ubuntu-24.04` | Image name, default `ubuntu-24.04`. Hetzner picks the x86 or ARM build that matches the type. |

## Behaviour

- **Prices**: live from `GET /pricing`, gross (VAT included) hourly price of each allowed type in the location, plus the hourly gross price of one primary IPv4, in microeuros, rounded up. Types not sold in the location are missing from the map. Non-EUR accounts are refused.
- **List**: servers selected by the owner label, then rechecked client-side for label and name.
- **Create**: checks name, type and user data (1 B to 32 KiB, supplied by the caller), resolves the firewall and SSH key, then creates the server with IPv4 and IPv6, the owner label and starts it. It does not wait for boot.
- **Delete**: refetches the server by ID and deletes it only if its owner label and name still match the given machine. An already gone server counts as deleted.

The SDK retries timed-out requests; a retried create fails on the unique name rather than creating a duplicate.
