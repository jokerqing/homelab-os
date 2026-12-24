# Install

[中文](INSTALL.md) | English

You need Go 1.26, Node.js 26, pnpm and python3 on your computer, and SSH key access to `root` on the gateway.

1. Mount a data disk on the gateway at `/mnt/nvme-docker` and create the directory:

   ```sh
   ssh root@<gateway> mkdir -p /mnt/nvme-docker/apps/hl-home
   ```

2. Describe your network in `site.json`. Start from the [example](../agent/site.example.json) and the [reference](../agent/SITE_CONFIG.md):

   ```sh
   cp agent/site.example.json site.json    # edit it, git ignores this file
   scp -O site.json root@<gateway>:/mnt/nvme-docker/apps/hl-home/
   ssh root@<gateway> chmod 600 /mnt/nvme-docker/apps/hl-home/site.json
   ```

3. Install. The script asks for a console password:

   ```sh
   pnpm install --frozen-lockfile
   ./deploy/deploy-from-mac.sh <gateway> --init
   ```

4. Turn on HTTPS. In `/mnt/nvme-docker/apps/hl-home/deploy` on the gateway, copy `.env.example` to `.env`, fill it in, then run:

   ```sh
   docker compose up -d caddy-tls
   ```

To update, run `./deploy/deploy-from-mac.sh <gateway>`. It tests and builds first, and puts the old version back if the new one fails its checks. To use another directory, set `HL_APP_DIR` and `HL_DATA_MOUNT` on every run.

---

## RouterOS + Docker Sidecar Deployment (Read-Only Mode)

When your main gateway runs MikroTik RouterOS v7 (for example, an RB5009), run HomeLab OS as a Docker container on a LAN host and poll telemetry over the RouterOS TLS REST API:

1. **Create a read-only RouterOS REST API user and TLS certificate**
   - Add a group and user allowing only `read,rest-api,api`, restricted to the Docker host IP, and store the password in `secrets/routeros.pass` (`chmod 600`).
   - Issue a server certificate from a local CA, enable `www-ssl` with `available-from` restricted to the Docker host IP, and export the CA certificate to `data/routeros-ca.crt`.

2. **Prepare configuration**
   - Copy [agent/site.routeros.example.json](../agent/site.routeros.example.json) to `data/site.json` (`chmod 600`) and fill in your `routeros` fields (see [agent/SITE_CONFIG.md](../agent/SITE_CONFIG.md)).
   - Copy [deploy/.env.routeros.example](../deploy/.env.routeros.example) to `.env` and set `HL_TLS_LISTEN` (for example `192.168.1.3:8443`).

3. **Build and start the container**

   ```sh
   docker build -t homelab-os:routeros .
   docker compose -f deploy/docker-compose.routeros.yml up -d
   ```

4. **Initialize the console password** (interactively in your own terminal):

   ```sh
   docker exec -it homelab-os /app/homelab-agent --init-auth -out /data/auth.json
   ```

   Open `https://<docker-host-ip>:8443` and accept the auto-generated self-signed certificate. In read-only mode, mutating gateway/firewall/reboot endpoints return `503 unavailable`.
