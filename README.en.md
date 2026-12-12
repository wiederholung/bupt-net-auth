# bupt-net-auth

[中文](README.md) · [Releases](https://github.com/wiederholung/bupt-net-auth/releases) · [Docker Hub](https://hub.docker.com/r/wiederholung/bupt-net-auth)

A headless Go client for the BUPT wired captive portal and **BUPT-portal** Wi-Fi. It checks connectivity at startup, signs in only when needed and verifies Internet access afterwards. No listening ports, privileged access or persistent volumes. An independent project for authorized use with your own account.

> **Release candidate 0.1.0-rc.1** · Simulated login flows are covered by tests. Full recovery after a real campus session expires remains unverified. Connect to the network first. The client does not manage Wi-Fi, change routes, sign out, or perform BUPT-mobile 802.1X authentication.

## Quick start

Run a credential-free diagnostic on the device that needs Internet access.

```sh
docker run --rm wiederholung/bupt-net-auth:0.1.0-rc.1 diagnose
```

| Result | Meaning |
| --- | --- |
| `online` | Internet access is available. Start the service to monitor future disconnects. |
| `required` | Both probes identified the same recognized portal. Check that this is a trusted campus connection. |
| `unknown` | Missing or conflicting evidence. Check DNS, proxy settings and routing. Credentials are withheld. |

**Security warning.** The portal uses plaintext HTTP. Address and form checks cannot prevent eavesdropping or gateway impersonation. Use only on a trusted BUPT network, use a dedicated campus network password and stop the client before moving to another network.

Copy [.env.example](.env.example) to a private local `.env` file and set `BUPT_USERNAME` and `BUPT_PASSWORD` without shell quotes. Do not commit or share the populated file.

```sh
docker run -d --name bupt-net-auth --restart unless-stopped --env-file .env wiederholung/bupt-net-auth:0.1.0-rc.1
docker logs -f bupt-net-auth
```

The same command uses the default bridge on Linux, NAS devices and Docker Desktop for Windows with Linux containers. Images target `linux/amd64` and `linux/arm64`. The alternative image is `ghcr.io/wiederholung/bupt-net-auth:0.1.0-rc.1`. The container must use the intended campus uplink. The client ignores proxy environment variables but cannot override system VPNs, transparent proxies or policy routing.

To stop and remove the service, run `docker rm -f bupt-net-auth`. This leaves the network session intact. Recreate the container after changing environment variables.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `BUPT_USERNAME` or `BUPT_USERNAME_FILE` | Required for login | Network account or path to a file containing it |
| `BUPT_PASSWORD` or `BUPT_PASSWORD_FILE` | Required for login | Network password or path to a file containing it |
| `CHECK_INTERVAL` | `60s` | Normal check interval, 10s to 1h |
| `RETRY_INTERVAL` | `10s` | Initial retry delay, 5s to 5m. Doubles up to 5m |
| `HTTP_TIMEOUT` | `5s` | Per-request timeout, 1s to 15s |

For Docker Secrets or read-only mounts, set the corresponding `_FILE` variable instead of a direct value. Each file must contain one line readable by UID/GID `65532:65532`. Files are read at startup. Spaces are preserved and a trailing line ending is removed.

```dotenv
BUPT_USERNAME_FILE=/run/secrets/username
BUPT_PASSWORD_FILE=/run/secrets/password
```

## Login decisions

1. Probe Microsoft Connect Test and Apple Captive Portal concurrently over IPv4 HTTP. One expected response suffices if the other matches or has a transport failure.
2. Require two direct redirects to the same allowed portal, wired `10.3.8.211` or wireless `10.3.8.216`. The client understands Location headers, HTML refresh tags and limited script redirects. It retains controller parameters and declines unknown intermediaries.
3. Check the login form and session cookie before submitting once to the same gateway. Never forward credentials across redirects. Depending on the response, poll `/dial` up to 30 times within one minute. Check Internet access after 2 seconds and, if needed, again 5 seconds later.
4. Explicit credential rejection pauses authentication until restart. Three unconfirmed submissions pause login until Internet access returns or the process restarts. Landing page failures do not consume submission attempts.

Logs record state changes in UTC. The Docker health check reads a local heartbeat, independent of network status and credential errors. Run `docker exec bupt-net-auth /bupt-net-auth diagnose` for live network results.

## CLI and builds

Download the Windows, Linux or macOS archive for amd64 or arm64 from [Releases](https://github.com/wiederholung/bupt-net-auth/releases) and verify it against `SHA256SUMS`. Native executables read process environment variables and do not automatically load `.env`.

| Command | Purpose |
| --- | --- |
| `run` (default) | Start the monitor |
| `login` | Check and sign in once if required |
| `check` / `diagnose` | Print status / detailed probe results without reading credentials |
| `version` / `help` | Show version / usage |
| `healthcheck` | Check container liveness |

One-shot network commands return 0 when online, 1 when connectivity is unconfirmed and 2 for usage or configuration errors. Build with Go 1.26 or newer.

```sh
go test ./...
go vet ./...
go build ./cmd/bupt-net-auth
```

Tags such as `v0.1.0-rc.1` publish archives, checksums, generated release notes and GHCR images. Image tags omit the leading `v`. Only stable releases update `latest`. Configure the repository Actions secret `DOCKERHUB_TOKEN` to also push to Docker Hub. CI uses mocked responses and offline container tests without campus credentials.

References include [BUPT](https://welcome.bupt.edu.cn/info/1003/1084.htm), [BYR NetWiki](https://netwiki.byr.team/3-advanced/misc/cmdline-auth), [bupt-net-login](https://github.com/charlie0129/bupt-net-login) and [bupt-autologin](https://github.com/DeyangLiu123/bupt-autologin). Independent implementation under the [MIT license](LICENSE).
