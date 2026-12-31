# Déploiement manuel sur Raspberry Pi (ARM64)

Deux conteneurs Docker Compose, aucun port publié :

| Service | Rôle |
|---|---|
| `tailscale` | Nœud tailnet persistant, Serve HTTPS 443 → `http://127.0.0.1:8080`, Funnel désactivé |
| `autoscale` | Binaire Go statique (distroless nonroot), partage le netns de `tailscale` |

L'application écoute sur `127.0.0.1:8080` dans le netns partagé : seul Tailscale Serve l'atteint. Serve ajoute l'en-tête `Tailscale-User-Login`, que le code Go compare à `ADMIN_LOGIN`.

## Prérequis

- Raspberry Pi OS 64 bits, Docker Engine et le plugin Compose v2.
- `/dev/net/tun` présent (mode noyau : l'app joint la forge et le registre via le tailnet).
- Tailnet : HTTPS (certificats) et MagicDNS activés ; un tag (ex. `tag:forge-autoscale`) déclaré dans `tagOwners`.
- ACL : le tag doit joindre `FORGE_HOST:443` ; les admins doivent joindre le tag sur `443`.
- Clé d'authentification Tailscale : taguée, non éphémère, non réutilisable, pré-approuvée.

## Fichiers fournis par l'opérateur (hors dépôt)

```
/etc/forge-runner-autoscale/
├── autoscale.env    # modèle : deploy/autoscale.env.example
├── tailscale.env    # modèle : deploy/tailscale.env.example
└── bootstrap.sh     # script cloud-init des runners, monté en lecture seule
```

```sh
sudo install -d -m 755 /etc/forge-runner-autoscale
sudo install -m 600 deploy/autoscale.env.example /etc/forge-runner-autoscale/autoscale.env
sudo install -m 600 deploy/tailscale.env.example /etc/forge-runner-autoscale/tailscale.env
# bootstrap.sh : lisible par l'uid 65532 du conteneur, jamais inscriptible par groupe/autres (refusé par le code).
sudo install -o 65532 -g 65532 -m 600 ./bootstrap.sh /etc/forge-runner-autoscale/bootstrap.sh
```

Exécuter Compose avec un compte qui peut lire les deux fichiers de configuration. Garder les secrets hors du dépôt.

Chemins différents : exporter `AUTOSCALE_ENV_FILE`, `TAILSCALE_ENV_FILE`, `BOOTSTRAP_SCRIPT_FILE` avant `docker compose`. `TS_HOSTNAME` fixe le nom du nœud (défaut `forge-autoscale`).

## Variables

| Variable | Obligatoire | Rôle |
|---|---|---|
| `RUN_MODE` | oui | `observe` (aucune création) ou `live` |
| `PUBLIC_URL` | oui | Origine exacte `https://<TS_HOSTNAME>.<tailnet>.ts.net`, sans chemin ni `/` final |
| `ADMIN_LOGIN` | oui | Login tailnet autorisé, comparé à `Tailscale-User-Login` |
| `FORGE_HOST` | oui | Hôte de la forge (nom seul) |
| `FORGE_TOKEN` | oui | Jeton API de la forge |
| `FORGE_PERMANENT_RUNNER_GUARANTEED` | non | `false` garde un temporaire facturé. `true` autorise le retrait du dernier temporaire si vous garantissez un permanent inscrit. |
| File et statistiques des jobs | automatique | `GET /_runner/automation/queue`, avec `FORGE_TOKEN` |
| `FORGE_REGISTRY_HOST` | oui | Hôte du registre (nom seul) |
| `HCLOUD_TOKEN` | si Hetzner | Jeton API Hetzner Cloud. Vide, Hetzner est désactivé, sauf si `PROVIDER=hetzner`. |
| `UPCLOUD_TOKEN` | si UpCloud | Jeton API UpCloud. Vide, UpCloud est désactivé, sauf si `PROVIDER=upcloud`. |
| `UPCLOUD_ZONE`, `UPCLOUD_OWNER`, `UPCLOUD_PLANS`, `UPCLOUD_SSH_KEY`, `UPCLOUD_VAT_PERCENT`, `UPCLOUD_TEMPLATE` | voir code | Paramètres des serveurs créés, voir `docs/upcloud.md` |
| `PROVIDER` | non | Fournisseur des runners de la fenêtre : `hetzner` (défaut) ou `upcloud`. Un runner à la demande choisit le sien dans l’interface. |
| `PUSHOVER_TOKEN`, `PUSHOVER_USER` | non | Jeton de l’application et clé utilisateur, ensemble |
| `HETZNER_LOCATION`, `HETZNER_OWNER`, `HETZNER_FIREWALL`, `HETZNER_SSH_KEY`, `HETZNER_IMAGE`, `HETZNER_SERVER_TYPES` | voir code | Paramètres des serveurs créés (`internal/driver/hetzner.go`) |
| `DATA_DIR` | fixé | `/data`, volume `autoscale-data` |
| `FORGE_BOOTSTRAP_FILE` | fixé | `/config/bootstrap.sh` |
| `TS_AUTHKEY` | 1er démarrage | Clé Tailscale (fichier `tailscale.env`) |
| `TS_EXTRA_ARGS` | conseillé | `--advertise-tags=tag:…` |

## Installation

```sh
git clone https://github.com/SkYNewZ/forge-runner-autoscale.git ~/forge-runner-autoscale && cd ~/forge-runner-autoscale
docker compose config --quiet          # valide compose + fichiers env
docker compose build                   # build natif arm64 sur le Pi
docker compose up -d
docker compose logs -f tailscale       # attendre "Startup complete"
docker compose exec tailscale tailscale serve status
```

Ouvrir `PUBLIC_URL` depuis un appareil du tailnet connecté avec `ADMIN_LOGIN`.

Build depuis une autre machine (option) :

```sh
docker buildx build --platform linux/arm64 -t forge-runner-autoscale:local --load .
docker save forge-runner-autoscale:local | ssh <pi> docker load
# sur le Pi : docker compose up -d --no-build
```

## Passage en `live`

Pour revenir à zéro temporaire, fixez `FORGE_PERMANENT_RUNNER_GUARANTEED=true` et maintenez au moins un runner manuel inscrit en permanence. Il peut être hors ligne ou en maintenance. Un runner en cours de retrait (`leaving`) ne compte plus. Le jeton du script ne permet pas de vérifier cette garantie. Sans garantie, laissez `false`. Le temporaire conservé reste facturé même après un arrêt.

1. Laisser tourner en `observe`, vérifier les décisions dans l'interface et les logs.
2. Éditer `RUN_MODE=live` dans `autoscale.env`.
3. `docker compose up -d autoscale` (recrée le conteneur avec le nouvel env).

## Changer de fournisseur

1. Changer `PROVIDER` et recréer le conteneur. Garder le jeton de l’ancien fournisseur tant qu’il lui reste un runner actif, sinon l’application refuse de démarrer.
2. Dans l’interface, enregistrer la fenêtre ou les réglages avec une machine du nouveau fournisseur. D’ici là, aucun runner n’est créé automatiquement.

## Mise à jour

```sh
git pull && docker compose build && docker compose up -d
```

Les volumes `tailscale-state` (identité du nœud) et `autoscale-data` (état) survivent. `TS_AUTHKEY` n'est plus lue une fois l'état présent : la clé peut expirer sans effet.

## Arrêt et dépannage

- Arrêt : `docker compose down` (garde les volumes). `down -v` efface l'identité Tailscale et l'état : à éviter.
- `403` sur l'interface : login différent de `ADMIN_LOGIN`, ou appareil tagué (Serve n'envoie pas `Tailscale-User-Login` pour les nœuds tagués).
- Certificat absent : HTTPS non activé sur le tailnet.
- Forge injoignable : ACL du tag, ou `/dev/net/tun` absent.
- Vérifier qu'aucun port n'est publié : `docker compose ps` ne doit afficher aucun `0.0.0.0:`.
