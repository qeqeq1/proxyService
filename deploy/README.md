# njust-proxy

二进制由 GitHub Actions 构建，发布在 Releases，部署机不需要装 Go。

## Linux

```bash
sudo ./deploy/deploy.sh --origins "https://你的前端域名"
```

## Windows

```powershell
powershell -ExecutionPolicy Bypass -File .\deploy\deploy.ps1 -Origins "https://你的前端域名"
```

装完会打印两套地址：内网 `http://127.0.0.1:8081/__admin__`，外网 `https://<域名>/__admin__`。部署时加 `--public-host proxy.example.com`（Windows `-PublicHost`）就能让外网地址直接显示你的域名，而不是占位符。密码**首次安装时随机生成**并写进 `secrets.env`，重装不会覆盖；用 `--show-secrets`（Windows `-ShowSecrets`）查看。

## 国内网络

脚本会检测出口地区，在中国大陆时询问是否走镜像；也可以直接用镜像链接，省掉判断：

```bash
# Linux（jsDelivr）
curl -fsSL https://cdn.jsdelivr.net/gh/qeqeq1/proxyService@main/deploy/bootstrap.sh | sudo bash -s -- --origins "https://course.njust.store,https://course-preview.njust.store"
```

```powershell
# Windows
& ([scriptblock]::Create((irm https://cdn.jsdelivr.net/gh/qeqeq1/proxyService@main/deploy/bootstrap.ps1))) -Origins "https://course.njust.store,https://course-preview.njust.store"
```

二进制下载会先试 `https://ghfast.top/https://github.com/...`，失败换 `gh-proxy.com`，最后回官方源。想强制走镜像或官方源：

```bash
PROXY_MIRROR=cn     # 始终镜像
PROXY_MIRROR=github # 始终官方
```

镜像可能有缓存延迟，脚本更新后如果行为没变，用 `PROXY_MIRROR=github` 再跑一次。

`--origins` 默认是 `https://course.njust.store,https://course-preview.njust.store`。它留空时，所有带 `Origin` 的请求都会 403——Web 前端整个不可用，只有 curl/原生 App 能过。

`secrets.env` 里的存储密钥丢了，凭据库就解不开，记得单独备份。

升级就是重跑同一条命令；卸载加 `--uninstall`（Windows `-Uninstall`），配置和凭据库会保留。

## 升级到指定版本

`update-release.sh` 不依赖正在运行的旧版本，自己下载二进制、校验 sha256 与 Ed25519 签名、替换并重启，失败会换回 `.old`。

```bash
sudo bash deploy/update-release.sh --version v0.1.15
```

默认操作 8082 端口的 `njust-proxy-green`。其他实例用 `--unit`、`--conf`、`--bin`、`--port` 指定：

```bash
sudo bash deploy/update-release.sh --version v0.1.15 \
  --unit njust-proxy --conf /etc/njust-proxy \
  --bin /opt/njust-proxy/njust-proxy --port 8081
```

不能直连 GitHub 时加镜像前缀，拼接方式与后台「更新下载前缀」一致：

```bash
sudo bash deploy/update-release.sh --version v0.1.15 --mirror https://gh-proxy.com
```

需要同时把限流参数写成 2400 / 512 / 20 / 50 / 100 / 200，加 `--apply-limits`。这一步需要 `secrets.env` 里的后台密码。

## 升级出口节点

节点上用 `update-agent.sh`，它按本机架构选包，同样校验 sha256 与签名，重启后用本机状态端点核对版本：

```bash
sudo bash deploy/update-agent.sh --version v0.1.17 --mirror https://gh-proxy.com
```

默认 unit 是 `njust-proxy`，二进制在 `/opt/njust-proxy/njust-proxy`，状态端点是 `127.0.0.1:8098`。agent 没开状态端点时，脚本改用 `systemctl is-active` 判断，不会误判成失败。旧版本留在同目录的 `.old`。

## 忘记后台密码

```bash
sudo ./deploy/install.sh --show-secrets
# 或直接读
sudo grep PROXY_ADMIN_PASSWORD /etc/njust-proxy/secrets.env
```

Windows：`install.ps1 -ShowSecrets`，或 `Select-String PROXY_ADMIN_PASSWORD C://ProgramData//njust-proxy//secrets.env`。

重置密码不影响已保存的会话：

```bash
NEW=$(openssl rand -hex 12)
sudo sed -i "s|^PROXY_ADMIN_PASSWORD=.*|PROXY_ADMIN_PASSWORD=${NEW}|" /etc/njust-proxy/secrets.env
sudo systemctl restart njust-proxy
```

**密码可以重置，`PROXY_STORE_KEY` 不行**：密钥一换，旧凭据库全部解不开。`--show-secrets` 会把它一起打出来，注意别外传。

## 多出口（可选）

需要多个出口 IP 时，一台跑 controller，其余跑 agent。部署命令相同，加参数区分角色：

```bash
# controller（原机器，凭据库仍在这里）
njust-proxy --agent-mode=controller --node-token=<共享令牌> ...

# agent（任意出网机器，不需要 store 与白名单配置）
njust-proxy --agent-mode=agent --controller-url https://proxy-sh.njust.store \
  --node-id bj-1 --node-token <共享令牌>
```

上游返回冻结页（「冻结」「拦截」+ IPv4）时，controller 会把该节点标记为降级，冷却 10 分钟。
细节见 `docs/多出口模式.md`。

反代注意：`/__agent__/poll` 是 25 秒长轮询，`proxy_read_timeout` 要大于 30 秒。
