# bupt-net-auth

[![CI](https://github.com/wiederholung/bupt-net-auth/actions/workflows/ci.yml/badge.svg)](https://github.com/wiederholung/bupt-net-auth/actions/workflows/ci.yml) · [English](README.en.md) · [下载](https://github.com/wiederholung/bupt-net-auth/releases) · [Docker Hub](https://hub.docker.com/r/wiederholung/bupt-net-auth)

北邮校园网自动认证服务，适用于普通有线网和已连接的 **BUPT-portal**。启动即检测，掉线后按需登录。Go 单文件，无监听端口，无需特权或持久卷。面向本人有权使用的设备和上网账号，非学校官方项目。

> **候选版 0.1.0-rc.1** · 认证流程经过模拟测试，真实掉线后的完整重连仍待验证。BUPT-mobile 使用 802.1X，连接由系统管理。本程序不连接 Wi-Fi、不修改路由、不注销账号。

## 先检查，再启动

在需要联网的设备上执行以下命令。无需账号，程序只访问两个外网检测站点。

```sh
docker run --rm wiederholung/bupt-net-auth:0.1.0-rc.1 diagnose
```

| 结果 | 含义与下一步 |
| --- | --- |
| `online` | 当前出口可联网，无需登录。可以启动服务等待以后掉线。 |
| `required` | 两项探测都被重定向到同一个已知北邮网关。确认接入可信校园网后再启动。 |
| `unknown` | 证据不足或冲突。先检查 DNS、代理和默认出口，程序不会发送密码。 |

**凭据安全** · 当前 Portal 使用明文 HTTP。固定网关地址和表单检查无法防止链路窃听或网关冒充。请仅在可信的校园网出口运行，使用上网密码，避免与其他服务共用密码。设备离开校园网时请停用服务。

将 [.env.example](.env.example) 复制为本地 `.env`，填写 `BUPT_USERNAME` 和 `BUPT_PASSWORD`。限制文件的读取权限，勿上传或截图。Docker 的 `--env-file` 中无需为值加引号。

```sh
docker run -d --name bupt-net-auth --restart unless-stopped --env-file .env wiederholung/bupt-net-auth:0.1.0-rc.1
docker logs -f bupt-net-auth
```

默认使用 Docker Bridge。Linux、NAS 和 Windows Docker Desktop（Linux 容器）使用相同命令。支持 `linux/amd64` 和 `linux/arm64`。也可用 `ghcr.io/wiederholung/bupt-net-auth:0.1.0-rc.1`。不依赖 Host 网络，不会自动绕过系统 VPN、透明代理或策略路由。容器与目标设备需共用待认证出口。

停止并移除此服务可执行 `docker rm -f bupt-net-auth`，不会注销现有网络会话。修改环境变量后需重建容器。

## 配置

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `BUPT_USERNAME` / `BUPT_USERNAME_FILE` | 无 | 上网账号或其文件路径，二选一 |
| `BUPT_PASSWORD` / `BUPT_PASSWORD_FILE` | 无 | 上网密码或其文件路径，二选一 |
| `CHECK_INTERVAL` | `60s` | 在线检查间隔，10 秒至 1 小时 |
| `RETRY_INTERVAL` | `10s` | 初始退避，5 秒至 5 分钟，逐次翻倍，最长 5 分钟 |
| `HTTP_TIMEOUT` | `5s` | 单次 HTTP 请求超时，1 至 15 秒 |

通过 Docker Secrets 或只读挂载提供单行凭据文件，可避免凭据值出现在容器环境变量中。容器内用户为 `65532:65532`，需有读取权限。程序启动时读取文件，保留密码中的空格，去掉末尾换行。例子如下。

```dotenv
BUPT_USERNAME_FILE=/run/secrets/username
BUPT_PASSWORD_FILE=/run/secrets/password
```

## 如何判断是否登录

1. 并发检查 Microsoft Connect Test 和 Apple Captive Portal 的 IPv4 HTTP 响应，忽略环境代理。一项符合预期且另一项同样符合预期或仅发生网络错误时，判定在线。
2. 只有两项都直接指向同一个允许的网关（有线 `10.3.8.211` 或无线 `10.3.8.216`）才进入认证。识别 HTTP Location、HTML 刷新及有限的脚本跳转。保留控制器参数，拒绝未知中间站点。
3. 校验登录表单和会话 Cookie，向同一网关提交一次。不会向重定向目标转发密码。按网关响应查询 `/dial`，最多 30 次、总计不超过 60 秒。之后等待 2 秒复查外网，必要时再等 5 秒复查。
4. 明确拒绝凭据时暂停至重启。三次可能已提交但无法确认联网时，暂停提交，直到检测到在线或服务重启。登录页加载失败不消耗提交次数。

日志仅记录状态变化，时间为 UTC。Docker 健康检查读取容器内的循环心跳文件，不发送网络请求。即使外网中断或密码错误，进程也能保持健康。用 `docker exec bupt-net-auth /bupt-net-auth diagnose` 查看实时网络状态。

## 原生程序与开发

从 [Releases](https://github.com/wiederholung/bupt-net-auth/releases) 下载 Windows、Linux 或 macOS 的 amd64 / arm64 压缩包，对照 `SHA256SUMS` 校验。解压后，原生程序读取进程环境变量，不会自动加载 `.env`。

| 命令 | 用途 |
| --- | --- |
| `run`（默认） | 常驻监控 |
| `login` | 单次检测并按需登录，不强制重新登录 |
| `check` / `diagnose` | 只读简报 / 详细探测，不读取凭据 |
| `version` / `help` | 查看版本 / 帮助 |
| `healthcheck` | Docker 内部存活检查 |

单次网络命令退出码为 0（在线）、1（未确认在线）、2（参数或配置错误）。开发需要 Go 1.26 或更高版本。

```sh
go test ./...
go vet ./...
go build ./cmd/bupt-net-auth
```

发布标签形如 `v0.1.0-rc.1`，镜像标签省略 `v`。稳定版才更新 `latest`。发布工作流生成跨平台安装包、校验和、变更记录和 GHCR 镜像。另设 Actions 仓库密钥 `DOCKERHUB_TOKEN` 后可同时推送 Docker Hub。CI 使用模拟响应和离线容器，不需要校园网凭据。

参考 [北邮官方说明](https://welcome.bupt.edu.cn/info/1003/1084.htm)、[BYR NetWiki](https://netwiki.byr.team/3-advanced/misc/cmdline-auth)、[bupt-net-login](https://github.com/charlie0129/bupt-net-login) 和 [bupt-autologin](https://github.com/DeyangLiu123/bupt-autologin)。本项目独立实现，采用 [MIT 许可](LICENSE)。
