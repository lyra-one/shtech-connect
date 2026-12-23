<p align="center">
  <img src="assets/shtech-connect.svg" alt="shtech-connect icon" width="112" height="112">
</p>

# shtech-connect

<p align="center">
  <a href="https://github.com/lyra-one/shtech-connect/releases/latest">
    <img src="https://img.shields.io/github/v/release/lyra-one/shtech-connect?color=9E1F32&label=Release" alt="Latest Release">
  </a>
  <a href="https://github.com/lyra-one/shtech-connect/actions/workflows/release.yml">
    <img src="https://github.com/lyra-one/shtech-connect/actions/workflows/release.yml/badge.svg" alt="Release CI">
  </a>
  <a href="go.mod">
    <img src="https://img.shields.io/github/go-mod/go-version/lyra-one/shtech-connect?color=00ADD8" alt="Go Version">
  </a>
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-555555" alt="Platforms">
  <a href="LICENSE">
    <img src="https://img.shields.io/badge/License-AGPL--3.0-9E1F32" alt="AGPL-3.0">
  </a>
  <a href="https://github.com/Mythologyli/zju-connect">
    <img src="https://img.shields.io/badge/Upstream-zju--connect%20v1.3.1-DFBE7B" alt="Upstream zju-connect">
  </a>
</p>

上海科技大学 aTrust VPN 单文件跨平台命令行客户端，基于 [`Mythologyli/zju-connect v1.3.1`](https://github.com/Mythologyli/zju-connect) 构建（[AGPL-3.0](LICENSE)）。

> 图标 [`assets/shtech-connect.svg`](assets/shtech-connect.svg) 为借鉴上科大视觉风格绘制的原创矢量图标；本项目为非官方开源工具，与上海科技大学无隶属关系。

将上科大默认配置、CAS 无回调交互登录、系统凭据存储、健康探测自愈、系统代理管理与结构化日志集成到单一 `CGO_ENABLED=0` 可执行文件中，无外部脚本或运行时依赖。

## 界面预览

> 以下为 `v0.1.11` 真实终端输出渲染。

<p align="center">
  <img src="assets/demo-start.png" alt="shtech-connect start preview" width="820">
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="assets/demo-status.png" alt="shtech-connect status and update check" width="100%">
      <br><sub><code>status</code> 状态总览与 <code>update --check</code> 更新检查</sub>
    </td>
    <td width="50%" align="center">
      <img src="assets/demo-doctor.png" alt="shtech-connect doctor diagnostics" width="100%">
      <br><sub><code>doctor</code> 一键环境体检</sub>
    </td>
  </tr>
</table>

## 特性

- **单一可执行文件**：支持 Windows（`amd64` / `arm64`）、macOS（`arm64` / `amd64`）、Linux（`amd64`）。
- **内置学校配置**：预置网关 `vpn.shanghaitech.edu.cn:443`、`auth/cas`、登录域 `Shanghaitech.edu.cn`、本地代理 `127.0.0.1:11080`（SOCKS5）与 `127.0.0.1:11081`（HTTP），回退 DNS 默认为 `223.5.5.5`。
- **内嵌网关解析**：通过临时本机 UDP 端口（`127.0.0.1:0`）结合 DoH 解析网关地址，失败时回退至 `59.78.171.240`，不占用固定端口。
- **CAS 自动认证**：原生 `crypto/aes` 实现表单密码加密；无论首次登录或会话过期，交互仅涉及学号、隐藏密码与学校要求的验证码。遇到图形验证码时主动中止，不绕过验证。
- **凭据安全存储**：Windows 使用 DPAPI，macOS 使用 Keychain（经 `security -i` 标准输入写入），Linux 或自动化场景支持环境变量 `SHTECH_USERNAME` / `SHTECH_PASSWORD`。不落盘明文密码。
- **可观测与自愈**：
  - 终端输出与结构化 JSON Lines 日志（`events.jsonl`，`2 MB × 5` 自动轮转）双路写入，支持 `trace_id` 串联与敏感字段自动脱敏。
  - 双通道（HTTP CONNECT / SOCKS5）定期探测，支持会话失效自动重登与冷却退避。
  - 节点刷新探测全失败时保留上次可用节点并记录 `WARN`，避免误清空可用节点池。
  - 多网关线路错峰 TLS 竞速建连：首节点慢或失败时快速切换备用网关并冷却故障节点，直接复用胜出的 TLS 连接。
  - 网关防回环断路器：在代理拨号入口直接拒绝指向活跃 VPN 网关 `IP:port` 的请求（含 IPv6），避免误配 Clash TUN 时陷入递归死循环。
  - 授信设备绑定：登录后自动尝试绑定当前设备（可通过 `auto_trust: false` 关闭）并在强制重登时保留 `device_id`，减少后续短信验证。
  - 显式标注远端 DNS 上游地址，并在直连回退 DNS 返回 `198.18.0.0/16` Fake-IP 时输出告警。

## 安装

从 [Releases](https://github.com/lyra-one/shtech-connect/releases) 下载对应平台的压缩包与 `SHA256SUMS.txt`：

**macOS / Linux**

```sh
# 以 macOS Apple Silicon 为例
tar -xzf shtech-connect-darwin-arm64.tar.gz
install -m 0755 shtech-connect ~/.local/bin/shtech-connect
shasum -a 256 -c <(grep darwin-arm64 SHA256SUMS.txt)
```

**Windows（PowerShell）**

解压后可直接双击 `shtech-connect.exe` 或运行 `.\shtech-connect.exe`；首次交互启动且未在 `PATH` 中时（自动跳过临时目录、U 盘与网络盘），程序会询问一次是否安装至 `%LOCALAPPDATA%\Programs\shtech-connect` 并加入当前用户 `PATH`（免管理员权限，保留 `REG_EXPAND_SZ` 并广播 `WM_SETTINGCHANGE`；选 `N` 将记住选择不再提示）。也可以随时手动执行一键安装：

```powershell
Expand-Archive shtech-connect-windows-amd64.zip -DestinationPath .\shtech-connect
Get-FileHash shtech-connect-windows-amd64.zip -Algorithm SHA256
# 与 SHA256SUMS.txt 核对无误后，一键安装并加入当前用户 PATH：
cd .\shtech-connect
.\shtech-connect.exe install
# 重新打开 PowerShell 后即可直接运行 shtech-connect：
Get-Command shtech-connect
```

若不想安装或修改 `PATH`，也可以直接在解压目录内加上 `.\` 前缀临时运行（PowerShell 出于安全策略不会在当前目录直接查找裸命令名）：

```powershell
cd .\shtech-connect
.\shtech-connect.exe start --proxy auto
.\shtech-connect.exe stop
```

**从源码构建**（需要 Go 1.25.6+）

```sh
git clone https://github.com/lyra-one/shtech-connect.git
cd shtech-connect
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o shtech-connect ./cmd/shtech-connect
```

## 快速开始

```sh
# 1. 配置学校账号与密码（Windows DPAPI / macOS Keychain）
shtech-connect login

# 2. 启动 VPN（未运行则前台鉴权后转入后台无窗常驻；已在运行则直接实时探测诊断并在异常时自动重连）
shtech-connect
# 如需指定策略或留在当前终端实时看日志：
shtech-connect start --proxy auto --foreground

# 3. 环境逐项体检（如需脚本 JSON 输出也保留 shtech-connect status --json）
shtech-connect doctor

# 4. 查询日志或获取日志文件路径
shtech-connect logs --level warn --tail 50
shtech-connect logs --path

# 5. 开启当前用户登录自启（无需管理员权限）
shtech-connect autostart on --proxy auto

# 6. 停止服务并恢复先前的系统代理设置
shtech-connect stop
```

> **Windows PowerShell 提示**：如果尚未将安装目录加入用户 `PATH`，请先进入解压目录并使用 `.\shtech-connect.exe`（例如 `.\shtech-connect.exe stop`），否则会提示 `CommandNotFoundException`。

## 网络模式与 Clash 共存

### 无 Clash 环境

推荐默认配置（`--proxy auto`），**默认不再启用全局系统代理**，而是自动配置本地 **PAC 智能分流**（`http://127.0.0.1:11082/proxy.pac`）：

1. 仅以下流量走 `shtech-connect`（`127.0.0.1:11081`），其余网站全部 `DIRECT` 直连且**不执行 `dnsResolve`**：
   - `shanghaitech.edu.cn` 及子域名（`ids`、`vpn` 登录/网关入口始终 `DIRECT`）；
   - 校园网与 aTrust 下发的 IPv4 网段（默认含 `10.13.0.0/16`、`10.15.0.0/16`、`10.19.0.0/16`，自动剔除 `0.0.0.0/0`、`127.0.0.0/8` 与网关 IP）；
   - 服务端下发的**具体域名**（自动过滤 `.com`、`.org`、`.gov`、`.cn`、`.net` 等泛顶级域，防止 PAC 退化为变相全局代理）；
   - 内置常见**需校园网授权的科研期刊、出版社与学术数据库域名**（IEEE、ACM、Nature、Science、Elsevier/ScienceDirect、Springer、Wiley、Taylor & Francis、Sage、Cambridge、OUP、APS、AIP、IOP、ACS、RSC、Cell、Lancet、NEJM、BMJ、JSTOR、Web of Science、Scopus、CNKI、万方、维普等）；
   - 用户在 `config.json` 中通过 `custom_proxy_domains` 追加的自定义域名（可通过 `custom_direct_domains` 强制直连，或 `disable_builtin_academic_domains: true` 关闭内置期刊列表）。
2. 遵循系统代理的浏览器（Chrome、Edge、Safari 等）会自动加载 PAC；Firefox 需确认启用「使用系统代理设置」。命令行工具（`curl`、`git`、`ssh`）不解析 PAC，可按需使用本地 `127.0.0.1:11080`（SOCKS5）/ `127.0.0.1:11081`（HTTP）或显式指定 `--proxy global`。
3. 如确实需要全部流量经由本地 HTTP 代理（交由服务端原始清单分流），可显式传入 `--proxy global`。
4. 执行 `shtech-connect stop`、关闭窗口或进程异常退出时，守护进程 `proxy-guard` 会自动还原原有系统代理与 PAC 设置。
5. 可随时运行 `shtech-connect pac` 查看当前规则汇总（加 `--print` 打印完整脚本、`--json` 查看明细、`--output proxy.pac` 导出文件）。

### 与 Clash 共存（尤其是 TUN 模式）

当 Clash TUN 接管系统默认路由与 DNS 时，两个代理工具作用于同一网络层，必须在边界上明确分流规则：

- `shtech-connect` 进程、`ids.shanghaitech.edu.cn`、`vpn.shanghaitech.edu.cn` 及对应网关网段必须走 `DIRECT`，且认证域名需排除 `fake-ip`，避免握手回环或登录死锁。
- 浏览器发起的校内请求由 Clash 接管，需通过规则转发至本地 `127.0.0.1:11080`（SOCKS5）。
- 为避免越界修改其他软件配置，`shtech-connect` 不会在启动时静默改写 Clash 配置，而是提供显式辅助子命令：

```sh
# 检查 Clash 运行状态与必需的 DIRECT 规则
shtech-connect clash status

# 预览或安全应用 Clash Verge Rev 的全局扩展脚本（Script.js）
shtech-connect clash apply --dry-run
shtech-connect clash apply

# 输出适用于当前或指定系统的完整 Script.js 片段
shtech-connect clash snippet --os darwin
shtech-connect clash snippet --os windows
```

`clash apply` 的行为约定：

- 目标 `Script.js` 不存在时创建最小可用脚本。
- 检测到旧版 `PROCESS-NAME,zju-connect,DIRECT` 规则时，先生成带时间戳的备份文件，再安全追加 `PROCESS-NAME,shtech-connect,DIRECT`。
- 检测到其他自定义脚本时拒绝覆盖，并提示通过 `clash snippet` 手动合并。
- 所有变更写入 `events.jsonl` 审计；完成后需在 Clash Verge Rev 中刷新或重启使规则生效。

> **关于学术资源规则导出**：服务端下发的 aTrust 清单同时包含域名条目与 IP 段条目，其中多数科研期刊站点通过 IP 段匹配。`export-clash-rules` 仅导出显式域名条目（生成 Clash `rule-provider` YAML），不能单独代表全部数据库资源；在有 Clash 的环境中，可结合代理规则、浏览器分流扩展或按需使用 `--proxy global`。

### 系统代理策略（`--proxy`）

| 策略 | 行为 |
| --- | --- |
| `auto`（默认） | 未检测到 Clash/mihomo 运行时自动启用 **PAC 智能分流**（`http://127.0.0.1:11082/proxy.pac`，不设全局代理）；检测到 Clash 时保持系统代理不变 |
| `pac` | 无论 Clash 是否运行，强制启用 **PAC 智能分流**（仅校园网 IP、上科大域名、具体服务端域名、科研期刊与自定义域名走代理，其余 `DIRECT`） |
| `global` | **显式全局选项**：强制将系统 HTTP/HTTPS 代理指向 `127.0.0.1:11081`（内部仍按服务端原始清单分流） |
| `off` | 不修改系统代理，仅监听本地 `127.0.0.1:11080`（SOCKS5）、`127.0.0.1:11081`（HTTP）与 `127.0.0.1:11082/proxy.pac` |

## 命令参考

| 命令 | 说明 |
| --- | --- |
| `shtech-connect [start] [--proxy auto\|pac\|global\|off] [--foreground] [--debug] [--no-pause] [--no-update-check] [--state-dir DIR]` | 未运行则鉴权后后台常驻；已在运行则直接实测隧道诊断，异常时立即触发重连（`auto` 默认 PAC 分流，`global` 为可选全局模式） |
| `shtech-connect status [--json] [--state-dir DIR]` | 实测 HTTP/SOCKS5 隧道并输出状态（主要供脚本 `--json` 使用；交互场景直接运行 `shtech-connect` 即可诊断） |
| `shtech-connect stop [--state-dir DIR]` | 通过本机令牌鉴权的控制接口优雅停止并还原系统代理/PAC |
| `shtech-connect doctor [--state-dir DIR]` | 逐项检查状态目录、凭据、网关、DNS、CAS 登录页、Clash 规则、系统代理/PAC 与隧道 |
| `shtech-connect pac [--print] [--output FILE] [--json] [--state-dir DIR]` | 查看智能分流 PAC 规则汇总（过滤泛顶级域后的域名与 CIDR），或打印/导出 `proxy.pac` |
| `shtech-connect logs [--level warn] [--component node] [--since 1h] [--tail 50] [--json] [--path]` | 过滤查询 `events.jsonl`，或仅输出日志文件路径 |
| `shtech-connect login [--state-dir DIR]` | 将学号与密码加密保存至系统凭据库 |
| `shtech-connect logout [--state-dir DIR]` | 删除已保存的系统凭据 |
| `shtech-connect trust status\|bind\|unbind [--state-dir DIR]` | 查看授信设备状态，或绑定/解绑当前设备（减少后续重登时的短信验证） |
| `shtech-connect autostart on\|off\|status [--proxy auto\|pac\|global\|off]` | 管理当前用户登录自启（macOS LaunchAgent / Windows `HKCU\...\Run`） |
| `shtech-connect clash status\|snippet\|apply [--os darwin\|windows\|linux] [--dry-run]` | 检查、生成或安全更新 Clash Verge Rev 的 `Script.js` |
| `shtech-connect export-clash-rules [--include-academic] [--output FILE] [--state-dir DIR]` | 将服务端具体域名清单（自动过滤泛顶级域；可选附带内置科研期刊）导出为 Clash `rule-provider` YAML |
| `shtech-connect install` | 复制自身到用户目录（Windows `%LOCALAPPDATA%\Programs\shtech-connect` / Unix `~/.local/bin`）并安全加入用户 `PATH`（免管理员，新开窗口生效） |
| `shtech-connect uninstall` | 从用户 `PATH` 移除并删除已安装的可执行文件 |
| `shtech-connect update [--check] [--yes]` | 从 GitHub Releases 检查更新、校验 `SHA256SUMS.txt` 并原子替换当前可执行文件 |
| `shtech-connect version` | 显示版本号、提交哈希与构建时间 |
| `shtech-connect help` | 显示帮助信息 |

## 配置、环境变量与日志路径

**默认状态与日志目录**

| 平台 | 路径 |
| --- | --- |
| Windows | `%LOCALAPPDATA%\shtech-connect\` |
| macOS | `~/Library/Application Support/shtech-connect/` |
| Linux | `$XDG_STATE_HOME/shtech-connect/`（默认 `~/.local/state/shtech-connect/`） |

目录内主要文件：`events.jsonl`（结构化日志）、`config.json`（可选覆盖配置）、`client-data.json`（会话缓存，`0600`）、`runtime.json`（运行态与随机控制令牌，`0600`）、`prev-proxy.json`（系统代理/PAC 备份）、`domains.json`（服务端域名缓存）、`ip-resources.json`（过滤后的 IPv4 CIDR 缓存）。

**环境变量**

| 变量 | 用途 |
| --- | --- |
| `SHTECH_USERNAME` / `SHTECH_PASSWORD` | 覆盖系统凭据库提供 CAS 登录凭据（适合 Linux 或自动化环境） |
| `SHTECH_CONNECT_STATE_DIR` | 覆盖默认状态与日志目录 |
| `NO_COLOR` / `FORCE_COLOR` | 禁用或强制启用终端配色主题（默认在交互终端启用，Windows 10+ 自动开启 VT；`events.jsonl` 始终为纯 JSON） |
| `SHTECH_NO_PAUSE` | 出错退出时不保留 Windows 独立控制台窗口（等效于 `--no-pause`） |

**可选 `config.json` 字段**

```json
{
  "socks_bind": "127.0.0.1:11080",
  "http_bind": "127.0.0.1:11081",
  "pac_bind": "127.0.0.1:11082",
  "secondary_dns": "223.5.5.5",
  "gateway_fallback_ip": "59.78.171.240",
  "probe_target": "10.19.29.162:22",
  "node_refresh_seconds": 300,
  "watch_interval_sec": 30,
  "watch_max_fails": 2,
  "relogin_cooldown_sec": 300,
  "proxy_mode": "auto",
  "custom_proxy_domains": [],
  "custom_direct_domains": [],
  "disable_builtin_academic_domains": false,
  "auto_trust": true,
  "check_updates": true,
  "debug": false
}
```

## 隐私与安全

- 日志出口自动脱敏 `password`、`SID`、`SignKey`、`DeviceID`、`ticket`、`Cookie`、`token`、`authorization`、`sms_code` 等敏感字段。
- `secondary_dns`（默认 `223.5.5.5`）仅在隧道内校内主 DNS 解析失败时作为直连公网回退使用。
- 会话缓存与本机控制令牌文件权限设为 `0600`，`runtime.json` 中的令牌不会在 `/status` HTTP 响应中回显。
- 仓库与 Release 不包含任何账号、凭据或会话文件。

## 常见问题（FAQ）

### Windows PowerShell 提示 “无法将项识别为 cmdlet”（`CommandNotFoundException`）

Release 提供的是免安装单文件压缩包，解压后不会自动注册到 `PATH`；同时 PowerShell 出于安全策略默认不会从当前目录（`.`）查找可执行文件，因此直接输入 `shtech-connect stop` 会报 `ObjectNotFound` / `CommandNotFoundException`。

排查与解决：

1. 确认是否已在 `PATH` 中：`Get-Command shtech-connect` 或 `where.exe shtech-connect`。
2. **临时运行**：在解压目录内改用 `.\shtech-connect.exe stop`（带上 `.\` 前缀与 `.exe`）。
3. **永久免前缀**：运行 `.\shtech-connect.exe install`（或在首次交互启动提示时选 `y`），完成后**重新打开 PowerShell 窗口**。

## 与上游的差异

本项目尽量保持上游 `Mythologyli/zju-connect v1.3.1` 目录结构不变，仅包含 9 处小型定向补丁，便于后续同步上游更新。详见 [PATCHES.md](PATCHES.md)。

## 开源协议

遵循上游 [`Mythologyli/zju-connect`](https://github.com/Mythologyli/zju-connect) 的 **GNU Affero General Public License v3.0（AGPL-3.0）** 协议，完整文本见 [LICENSE](LICENSE)。
