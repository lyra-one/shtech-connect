# Upstream Patches (`Mythologyli/zju-connect v1.3.1`)

`shtech-connect` keeps the upstream repository structure intact and applies only 5 small, targeted patches so future upstream rebases stay simple:

1. **`log/log.go`**: Added `SetOutput(io.Writer)` and routed `NewLogger` through the shared writer so all upstream logs (including `[SOCKS5]`) flow through `internal/shtech/obs` with redaction and structured JSONL persistence.
2. **`client/atrust/node.go` & `client/atrust/client.go`**:
   - Preserved previous reachable nodes in `updateBestNodes` when a 300s refresh probe returns no reachable node (emitting a loud `WARN` instead of silently clearing `BestNodes` into `no available aTrust node`).
   - Logged per-node unreachable probe details (`success=X/3`).
   - Exposed `Client.NodeStatus()` snapshot for `status` and `runtime.json`.
3. **`resolve/resolver.go`**:
   - Recorded `remoteDNSAddr` and `secondaryDNSAddr`, added `RewriteDNSError` to replace Go's misleading system resolver address (e.g. Tailscale MagicDNS `[fd7a:115c:a1e0::53]:53`) with the actual tunnel DNS upstream.
   - Added `WARN` detection when `secondaryResolver` returns Clash/TUN Fake-IP addresses (`198.18.0.0/16` or `198.19.0.0/16`).
4. **`service/keep_alive.go`**:
   - Annotated TCP KeepAlive DNS errors using `resolve.RewriteDNSError`.
5. **`internal/hook_func/terminal_func.go`**:
   - Added `ResetTerminalFuncs()` so in-process session restarts do not accumulate stale cleanup closures.
6. **`client/atrust/auth/cas.go` & `client/atrust/auth/login_method.go`**:
   - Added optional `CASCallbackProvider func(loginURL string) (string, error)` so `shtech-connect` never falls back to the manual `Please enter the callback url:` prompt (including when a cached `client-data.json` is expired on the server).
