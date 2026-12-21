# shtech-connect

Single-binary cross-platform CLI for ShanghaiTech University aTrust VPN, built as a minimal fork of [`Mythologyli/zju-connect v1.3.1`](https://github.com/Mythologyli/zju-connect) (AGPL-3.0).

Zero Python, zero WSL, zero OpenSSL, zero `.cmd` wrappers.

## Key Features

- **Single binary (`CGO_ENABLED=0`)**: Runs natively on Windows (`amd64`/`arm64`), macOS (`arm64`/`amd64`), and Linux (`amd64`).
- **ShanghaiTech defaults built in**: Gateway `vpn.shanghaitech.edu.cn:443`, `auth/cas`, domain `Shanghaitech.edu.cn`, SOCKS5 `127.0.0.1:11080`, HTTP `127.0.0.1:11081`, fallback DNS `223.5.5.5` (avoids unreachable internal `10.13.6.2`).
- **Embedded gateway DNS fallback**: Resolves `vpn.shanghaitech.edu.cn` via DoH with verified fallback `59.78.171.240` on an ephemeral `127.0.0.1:0` UDP socket (no external DNS helper script).
- **Native Go CAS auto-login**: Uses stdlib `crypto/aes` CBC + PKCS#7 and stops cleanly on `CAPTCHA_REQUIRED` (never bypasses captchas).
- **OS-native credential storage**: Windows DPAPI, macOS Keychain, or `SHTECH_USERNAME`/`SHTECH_PASSWORD` env vars. Never stores plaintext passwords on disk.
- **Traceable observability**:
  - Dual output: concise console lines + rotating structured JSON Lines (`events.jsonl`, `2MB × 5`) with automatic secret redaction and `trace_id`.
  - Fixes misleading DNS error addresses (e.g. Tailscale MagicDNS `[fd7a:115c:a1e0::53]:53`) and flags Clash/TUN Fake-IP (`198.18.0.0/16`) interception.
  - Preserves last reachable node when 300s `updateBestNodes` probes fail transiently instead of dropping into `no available aTrust node`.
- **Smart system proxy & Clash coexistence**: `--proxy auto|global|off` (`auto` enables system HTTP proxy when Clash is not running and restores on exit; `global` forces system HTTP proxy regardless of Clash).
- **Export Clash rule-provider**: `export-clash-rules` dumps ShanghaiTech's authoritative server-issued campus + academic journal domain list to Clash YAML.

See [PATCHES.md](PATCHES.md) for the exact minimal upstream diff.

## Quick Start

```sh
# 1. Save credentials once (Windows DPAPI / macOS Keychain)
shtech-connect login

# 2. Start VPN with auto-healing and auto system proxy policy
shtech-connect start --proxy auto

# 3. Inspect health, node snapshot, proxy state, and Clash status
shtech-connect status
shtech-connect doctor

# 4. Query traceable structured logs
shtech-connect logs --level warn --tail 50

# 5. Export campus + academic journal rules for Clash/mihomo
shtech-connect export-clash-rules --output shanghaitech-domains.yaml

# 6. Enable login autostart (no admin rights required)
shtech-connect autostart on --proxy auto

# 7. Graceful shutdown & proxy restore
shtech-connect stop
```

## License

Licensed under **AGPL-3.0**, matching upstream [`Mythologyli/zju-connect`](https://github.com/Mythologyli/zju-connect).
