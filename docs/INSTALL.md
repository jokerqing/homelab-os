# 安装

中文 | [English](INSTALL.en.md)

电脑上需要 Go 1.26、Node.js 26、pnpm、python3，并能用 SSH 密钥登录网关的 `root`。

1. 在网关上把数据盘挂载到 `/mnt/nvme-docker`，建好目录：

   ```sh
   ssh root@<网关> mkdir -p /mnt/nvme-docker/apps/hl-home
   ```

2. 在 `site.json` 里描述你的网络，参考[示例](../agent/site.example.json)和[配置说明](../agent/SITE_CONFIG.md)（英文）：

   ```sh
   cp agent/site.example.json site.json    # 改成自己的，git 会忽略它
   scp -O site.json root@<网关>:/mnt/nvme-docker/apps/hl-home/
   ssh root@<网关> chmod 600 /mnt/nvme-docker/apps/hl-home/site.json
   ```

3. 安装，过程中会让你设置管理密码：

   ```sh
   pnpm install --frozen-lockfile
   ./deploy/deploy-from-mac.sh <网关> --init
   ```

4. 开启 HTTPS。在网关的 `/mnt/nvme-docker/apps/hl-home/deploy` 里把 `.env.example` 复制成 `.env`，填好后运行：

   ```sh
   docker compose up -d caddy-tls
   ```

更新时运行 `./deploy/deploy-from-mac.sh <网关>`：先测试和构建，新版本检查不通过就换回旧版本。想装到别的目录，每次运行都要设置 `HL_APP_DIR` 和 `HL_DATA_MOUNT`。

---

## RouterOS + Docker 旁路容器部署（只读模式）

如果你的主路由是 MikroTik RouterOS v7（如 RB5009），可将 HomeLab OS 部署在局域网的 Docker 宿主机上，通过只读 TLS REST API 采集遥测数据：

1. **在 RouterOS 创建只读 API 账号与 TLS 证书**
   - 创建仅允许 `read,rest-api,api` 的权限组与用户（限制 `address` 为 Docker 宿主机 IP），把随机密码写入宿主机的 `secrets/routeros.pass`（权限 `0600`）。
   - 创建本地 CA 并签发服务器证书，启用 `www-ssl`（`available-from` 限定为 Docker 宿主机 IP），将 CA 公钥导出到宿主机的 `data/routeros-ca.crt`。

2. **准备配置**
   - 参考 [agent/site.routeros.example.json](../agent/site.routeros.example.json) 创建 `data/site.json`（权限 `0600`），填写 `routeros.url`、`username`、`passwordFile`、`caFile`、`wanInterfaces`、`ports` 等字段（说明见 [agent/SITE_CONFIG.md](../agent/SITE_CONFIG.md)）。
   - 将 [deploy/.env.routeros.example](../deploy/.env.routeros.example) 复制为 `.env`，按需调整 `HL_TLS_LISTEN`（例如 `192.168.1.3:8443`）。

3. **构建并启动容器**

   ```sh
   docker build -t homelab-os:routeros .
   docker compose -f deploy/docker-compose.routeros.yml up -d
   ```

4. **初始化管理员密码**（在自己的终端里交互执行，不要把密码发到聊天里）

   ```sh
   docker exec -it homelab-os /app/homelab-agent --init-auth -out /data/auth.json
   ```

   打开 `https://<Docker宿主机IP>:8443` 并接受自签证书即可登录。一期只读模式下，修改路由/防火墙/重启等写操作会返回 `503 unavailable`。
