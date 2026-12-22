# Upstream Patches (`Mythologyli/zju-connect v1.3.1`)

`shtech-connect` is licensed under AGPL-3.0 (see `LICENSE`), keeps the upstream repository structure intact, and applies 9 small, targeted patches so future upstream rebases stay simple. All upstream files listed below carry a modification notice and were modified on `2026-12-21`.

1. **`log/log.go`** (`2026-12-21`): Added `SetOutput(io.Writer)` and routed `NewLogger` through the shared writer so all upstream logs (including `[SOCKS5]`) flow through `internal/shtech/obs` with redaction and structured JSONL persistence.
2. **`client/atrust/node.go` & `client/atrust/client.go`** (`2026-12-21`):
   - Preserved previous reachable nodes in `updateBestNodes` when a 300s refresh probe returns no reachable node (emitting a loud `WARN` instead of silently clearing `BestNodes` into `no available aTrust node`).
   - Logged per-node unreachable probe details (`success=X/3`).
   - Exposed `Client.NodeStatus()` snapshot for `status` and `runtime.json`, and `Client.GatewayAddrs()` for loopback protection.
   - Added staggered multi-gateway TLS racing (`raceDialTLS` / `dialNodeTLS`) with failure cooldown and winner promotion, reusing the winning TLS socket directly for tunnel auth.
   - Added `AutoTrustDevice` option in `SetupOptions`, `QueryTrustedDevices(...)`, and `PreflightAuth(...)` helpers, and updated `SetTrusted(...)` to use `QueryDeviceResult.IsTrusted()`.
3. **`resolve/resolver.go`** (`2026-12-21`):
   - Recorded `remoteDNSAddr` and `secondaryDNSAddr`, added `RewriteDNSError` to replace Go's misleading system resolver address (e.g. Tailscale MagicDNS `[fd7a:115c:a1e0::53]:53`) with the actual tunnel DNS upstream.
   - Added `WARN` detection when `secondaryResolver` returns Clash/TUN Fake-IP addresses (`198.18.0.0/16` or `198.19.0.0/16`).
4. **`service/keep_alive.go`** (`2026-12-21`):
   - Annotated TCP KeepAlive DNS errors using `resolve.RewriteDNSError`.
5. **`internal/hook_func/terminal_func.go`** (`2026-12-21`):
   - Added `ResetTerminalFuncs()` so in-process session restarts do not accumulate stale cleanup closures.
6. **`client/atrust/auth/cas.go` & `client/atrust/auth/login_method.go`** (`2026-12-21`):
   - Added optional `CASCallbackProvider func(loginURL string) (string, error)` so `shtech-connect` never falls back to the manual `Please enter the callback url:` prompt (including when a cached `client-data.json` is expired on the server).
7. **`dial/dialer.go`** (`2026-12-21`):
   - Added `ErrGatewayLoopback` and `SetBlockedAddrs([]string)` circuit breaker at the start of `Dial` and `DialIPPort` to refuse inbound proxy requests targeting active VPN gateway endpoints (IPv4 and IPv6).
8. **`client/atrust/tcptunnel.go` & `client/atrust/l3tunnel.go`** (`2026-12-21`):
   - Wired `dialNodeTLS` staggered racing into `TCP` tunnel dialing and candidate fallback with cooldown tracking into `L3Tunnel.connectConn`.
9. **`client/atrust/auth/device.go`** (`2026-12-21`):
   - Extended `QueryDeviceResult` with ShanghaiTech's `currentTrustStatus` (integer), `trustDeviceConfig`, `currentTrustDeviceCount`, `maxDeviceCount`, and `data` device list, and added `IsTrusted()`.
