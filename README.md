# shtech-connect

上海科技大学 aTrust VPN 单文件跨平台 CLI，基于 [`Mythologyli/zju-connect v1.3.1`](https://github.com/Mythologyli/zju-connect) 做极小补丁（**AGPL-3.0**）。

**零 Python、零 WSL、零 OpenSSL、零 `.cmd` 批处理胶水。**

---

## 核心特性

- **单一可执行文件（`CGO_ENABLED=0`）**：原生支持 Windows（`amd64` / `arm64`）、macOS（`arm64` / `amd64`）、Linux（`amd64`）。
- **内置上科大默认配置**：网关 `vpn.shanghaitech.edu.cn:443`、`auth/cas`、`Shanghaitech.edu.cn`、SOCKS5 `127.0.0.1:11080`、HTTP `127.0.0.1:11081`、回退公网 DNS `223.5.5.5`（避免直连校内不可达的 `10.13.6.2`）。
- **进程内 DoH DNS 兜底**：使用临时端口 `127.0.0.1:0` 自动解析 `vpn.shanghaitech.edu.cn`（DoH 失败回退已验证地址 `59.78.171.240`），彻底去掉外置 `gateway_dns_probe.py` 和固定 `15353` 端口。
- **无 `callback url` 交互**：内置惰性 `CASCallbackProvider` 与纯 Go AES-128-CBC CAS 登录。无论首次登录、无凭据还是旧会话失效，**交互只限：学号、隐藏密码、验证码（学校要求时）**；遇到图形验证码主动停止，绝不绕过验证。
- **系统级凭据加密存储**：Windows **DPAPI** / macOS **Keychain**（`security -i` 经 stdin 写入避免 `ps` 泄密）/ 环境变量 `SHTECH_USERNAME` & `SHTECH_PASSWORD`。不落盘明文密码。
- **可追溯、不吞错的日志与排障**：
  - 启动首行即打印 `events.jsonl` 日志路径（也可用 `shtech-connect logs --path` 查询）。
  - 双路输出：终端可读输出 + 结构化 JSON Lines（`2MB × 5` 自动轮转），每条带 `ts`、`level`、`component`、`event`、`trace_id`、`duration_ms`、`err`，出口自动脱敏密码/SID/SignKey/ticket/Cookie。
  - 修复上游误导性的系统 DNS 报错地址（如 Tailscale MagicDNS `[fd7a:115c:a1e0::53]:53`），并在回退 DNS 返回 `198.18.0.0/16` Fake-IP 时明确告警。
  - 修复上游 `updateBestNodes` 在 300s 探测全失败时清空 `BestNodes` 的缺陷：保留上次可用节点并打印 `WARN`。

完整上游差异见 [PATCHES.md](PATCHES.md)。

---

## 快速开始

```sh
# 1. 保存学号密码到系统凭据库（只需一次）
shtech-connect login

# 2. 启动 VPN（内置健康探测、断线自愈与代理策略管理）
shtech-connect start --proxy auto

# 3. 检查状态与一键体检
shtech-connect status
shtech-connect doctor

# 4. 查阅可追溯日志
shtech-connect logs --level warn --tail 50
shtech-connect logs --path

# 5. 开机登录自启（免管理员权限）
shtech-connect autostart on --proxy auto

# 6. 优雅停止并自动恢复系统代理
shtech-connect stop
```

常用命令完整说明可随时运行 `shtech-connect help`。

---

## 无 Clash 与有 Clash 的区别（重要）

### 场景一：没有 Clash（零额外配置，开箱即用）

最省心的用法——**不需要写任何分流规则**：
1. `shtech-connect start --proxy auto`（默认）会自动把系统 HTTP 代理指向 `127.0.0.1:11081`（已绕过 `localhost;127.*;ids.shanghaitech.edu.cn;vpn.shanghaitech.edu.cn;<local>`），并在 `stop` 时自动恢复原代理。
2. Chrome / Edge 等浏览器直接跟随系统代理把请求交给 `shtech-connect`。
3. `shtech-connect` 自动按上科大服务端下发的权威资源清单（实测含约 8 条域名 + 51 条 IP 段，**覆盖校园网及知网、Nature、Science、ScienceDirect、Wiley、IEEE、Springer、Web of Science 等常见科研期刊**）分流：命中清单走 `VPN`，其余普通网站自动 `DIRECT` 直连。

> 提示：若使用 Firefox，请在设置里确认勾选「使用系统代理设置」。若想即使检测到 Clash 也强制把系统代理指向 `127.0.0.1:11081`，使用 `--proxy global`。

### 场景二：同时使用 Clash（尤其是 TUN 模式）

**为什么有 Clash 还需要额外规则？**
坦诚说，这是一个**抽象泄漏（leaky abstraction）**——Clash TUN 工作在操作系统路由/虚拟网卡层，会拦截整机出站流量与 DNS：
- 如果不把 `shtech-connect` 进程、`ids.shanghaitech.edu.cn`、`vpn.shanghaitech.edu.cn` 及网关网段设为 `DIRECT`，Clash TUN 可能把 VPN 握手流量或登录页面回环送进 `11080` 导致死锁。
- 浏览器发起的校内域名/科研期刊流量同样由 Clash 接管，必须显式指向 `127.0.0.1:11080`（SOCKS5），`shtech-connect` 无法在自身进程内替另一个软件决定分流。
- 出于边界与安全原则，`shtech-connect` **不会在启动时静默修改用户的 Clash 配置**。

**我们提供了辅助子命令帮你一站式解决 Clash 配置：**

```sh
# 1. 检查 Clash 是否运行及 DIRECT 规则是否齐全
shtech-connect clash status

# 2. 预览（不改文件）或显式备份后自动创建/补丁 Clash Verge Rev 的 Script.js
shtech-connect clash apply --dry-run
shtech-connect clash apply

# 3. 如果你使用自定义 Script.js 或其他 Clash 客户端，打印完整可粘贴片段
shtech-connect clash snippet
shtech-connect clash snippet --os windows
```

`clash apply` 只会在用户显式执行时动作：
- `Script.js` 不存在 → 自动写入最小完整配置；
- 已包含旧版 `PROCESS-NAME,zju-connect,DIRECT` → 先生成带时间戳备份，再安全追加 `PROCESS-NAME,shtech-connect,DIRECT`（保留原有规则）；
- 已是无关自定义脚本 → **拒绝覆盖**，并提示用 `clash snippet` 手动合并；
- 操作写入 `events.jsonl` 留痕；完成后在 Clash Verge Rev 里**重启/刷新订阅**即可生效。

> **关于 Clash 下科研期刊规则的说明**：上科大服务端清单中仅包含少量显式域名（如 `library.shanghaitech.edu.cn`），大多数科研期刊是通过 **51 条 IP 段** 命中 VPN 的，因此仅靠 `export-clash-rules` 导出的域名列表并不代表全部期刊。如果需要在有 Clash 的电脑上完整访问科研期刊，可结合浏览器代理扩展将期刊域名指向 `127.0.0.1:11080`，或按需临时使用 `--proxy global`。

---

## 日志位置与隐私说明

| 系统 | 默认状态与日志目录 |
| --- | --- |
| Windows | `%LOCALAPPDATA%\shtech-connect\events.jsonl` |
| macOS | `~/Library/Application Support/shtech-connect/events.jsonl` |
| Linux | `$XDG_STATE_HOME/shtech-connect/events.jsonl`（默认 `~/.local/state/shtech-connect/events.jsonl`） |

- 默认 `secondary_dns = 223.5.5.5`：仅在隧道内校内主 DNS 解析失败时作为直连公网回退使用。
- 任何密码、SID、SignKey、Cookie、ticket、短信验证码均在日志出口自动脱敏，且绝不写入仓库或 Release。

---

## 开源协议

基于上游 [`Mythologyli/zju-connect`](https://github.com/Mythologyli/zju-connect)，采用 **AGPL-3.0** 协议开源。
