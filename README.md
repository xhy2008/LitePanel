# litepanel

单二进制服务器管理面板：终端 / 文件 / 快捷命令 / 下载 / 设置 五个标签页 +
右栏资源仪表。文件页支持 ZIP 压缩包不解压进入浏览（列表/预览/重命名/复制/移动/删除，路径写法 `/a.zip/sub/file`），压缩包右键可解压到指定目录（默认当前目录）；支持图片/视频/音频在线查看、UTF-8 文本查看/编辑（Markdown 可切换渲染模式，内容经净化）；浏览器不能直接播放的 AVI 等视频由前端 hls.js 接管，后端按需 HLS 分片：拖动进度条只让 ffmpeg 即时转对应时间段的分片，分片缓存在 `/tmp/litepanel-transcode`（tmpfs 内存盘，重启自动清空，7 天 / 1 GiB 自动清理）；文件列表为图片/视频/音频显示缩略图（视频缩略图/转码需 ffmpeg，音频取内嵌专辑封面），顶部显示当前目录文件夹/文件数量，目录属性用 du 统计大小。
前端产物 `go:embed` 进二进制，目标机上没有 Node。

- 目标环境：Ubuntu 24.04+（systemd、root）、任意架构
- 开发环境：本仓库日常在 Termux/Android 上开发，那条路径见文末

## 部署（Ubuntu，root）

```bash
git clone https://github.com/xhy2008/LitePanel && cd LitePanel
sudo apt install -y build-essential golang-go tmux aria2 nodejs npm ffmpeg
make web && make build          # 前端产物 → 嵌入 → bin/litepanel
sudo ./deploy/install.sh        # 也可 make install
```

`install.sh` 是幂等的，安装与升级共用：

- 二进制 → `/usr/local/bin/litepanel`；单元 → systemd；数据 → `/var/lib/litepanel/`
- **已有配置绝不被覆盖**：`/etc/litepanel/config.toml` 只在缺失时从模板生成
- **aria2 secret 只生成一次**（`/etc/litepanel/aria2.env`，0600）：换 secret
  会让面板里的值与 aria2 实际值分家，之后每个下载调用都回"未授权"
- 下载目录：**首次部署时询问**（回车用 `/var/lib/litepanel/downloads`；
  非交互安装自动用默认值），写入 env 文件；面板（设置页预填）与 aria2
  （`--dir`）读同一份，两边不会漂；之后改它在设置页热改，或由你同时改
  env + 重启两个服务
- `--tls`：首次部署时顺带自签一张 TLS 证书（SAN 含 127.0.0.1 +
  本机 tailscale IP）；对已有部署不生效
- `--uninstall`：停服务、删单元与二进制，**配置与数据默认保留**；加
  `--purge-data` 才连 `/etc/litepanel` 与 `/var/lib/litepanel` 一起删
- `systemctl enable` 两个服务：面板与 aria2 都开机自启（aria2 由 systemd
  托管，面板只连它的 RPC，永远不负责拉起它）

### 直接打开就能用（没有登录态）

接口**不鉴权**：面板只在内网用，任何能连上面板地址的客户端都能操作，
不需要登录、没有 cookie / 会话/ 密码这类状态要维护。

这个决定是有来由的：之前有密码与会话，手机 Chrome 关掉标签页几天之后
回来，面板会出现"要连点两次才下载、上传按钮点了没反应"的怪毛病（浏览器
手里的连接与登录态都已经死了，面板这边却在等一个不会再来的回音）。去掉
登录态之后这一整类问题都不存在。

### 局域网 / 全接口访问

想从局域网（或任意网卡）访问，把 `listen` 改成 `0.0.0.0` —— 它包含
tailscale0，所以局域网 IP 与 tailscale IP 同时可达，不必二选一：

```toml
listen = "0.0.0.0"
port = 9530
```

**但 `0.0.0.0` 会触发安全门禁**：必须启用 TLS 且证书/私钥文件真实存在，
否则面板拒绝启动。`install.sh` 会在启动服务前预检并把修复命令打出来 ——
**别忽略它**，直接跑下去只会让 systemd 反复重启、浏览器报"拒绝连接"。

### HTTPS

默认 `listen = "tailscale"` 时可以不折腾证书（tailnet 内部访问走明文即可）。
要证书的话面板只从 `cert_file`/`key_file` 读，不会自动签发，两条路任选：

```bash
# A. 项目自带生成器：把本机所有 IP（含局域网 IP）自动签进 SAN，
#    免手填 IP、不怕漏。输出到 /etc/litepanel/tls/{cert,key}.pem
sudo go run deploy/mkcert.go /etc/litepanel/tls

# B. openssl 手签（SAN 必须含要访问的每一个 IP，逗号分隔；
#    占位符要换成真地址，写了假的会 "bad ip address" 报错）
sudo mkdir -p /etc/litepanel/tls
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 \
  -keyout /etc/litepanel/tls/key.pem -out /etc/litepanel/tls/cert.pem \
  -days 3650 -nodes -subj "/CN=litepanel" \
  -addext "subjectAltName=IP:127.0.0.1,IP:::1,DNS:localhost,IP:<服务器局域网IP>"
sudo chmod 600 /etc/litepanel/tls/key.pem
```

签完把 `[tls]` 的 `enabled=true` + 两个路径填进 config，`systemctl restart
litepanel`。自签证书浏览器会警告一次（点"继续访问"）；换 IP 段要重签，
建议路由器给服务器做 DHCP 静态绑定。

### 升级

```bash
git pull && make web && make build && sudo ./deploy/install.sh
```

既知行为（设计 R1，不是 bug）：面板重启时**自己托管的 command 型服务会
全部停止**（子进程随面板进程组退出）；systemd 型服务不受影响。重启后在
服务页手动拉起前者。终端会话走 tmux，**不会**被重启打断（D5）。

### 验证

```bash
systemctl is-enabled litepanel aria2     # 两个 enabled
journalctl -u litepanel -n 5             # 启动失败摘要都在这
ps -o user= -p "$(pgrep -x litepanel)"   # root
curl -sk https://<地址>:9530/ -o /dev/null -w '%{http_code}\n'
```

冒烟脚本（对着装好的实例跑）：

```bash
make smoke                                  # 启动路径端到端（不需要口令）
make smoke-restart                          # kill -9 后 tmux 会话存活（D5）
```

### 排障速查（真机踩过的坑）

先看状态再看日志，`journalctl -u litepanel -n 10` 里一行 `litepanel: `
开头的摘要就是启动失败的全部原因（R4：启动失败一定有一句人话）。

| 症状 | 真实原因 | 修法 |
|---|---|---|
| 浏览器"拒绝连接"，且只在 `listen=0.0.0.0` 时 | 不是防火墙！是面板被安全门禁拒之门外、根本没启动（未启用 TLS）。绑具体 IP 能通就是因为没触发门禁 | `journalctl -u litepanel`，多半是 TLS；按上面 HTTPS 节配证书 |
| aria2 反复重启，日志 `Failed to open … session.txt` | 单元已自备该文件；若仍报错是旧单元未更新 | `git pull && sudo ./deploy/install.sh` |
| 下载页报"失败/未授权"，但 aria2 的 RPC 手动 curl 正常 | 面板 config 里没 `aria2_rpc_secret`（缺=按无 token 发，被 aria2 拒） | `printf '\naria2_rpc_secret = "%s"\n' "$(sed -n 's/^A2_RPC_SECRET=//p' /etc/litepanel/aria2.env)" >> /etc/litepanel/config.toml && systemctl restart litepanel` |
| 面板重启后自己托管的服务全停了 | 设计 R1 既知行为（command 型服务随面板进程组退出）；systemd 型与 tmux 终端不受影响 | 服务页手动拉起 |
| 放几天不动，回来点"上传/下载"要愣很久（下载条目/另存为对话框过很久才出现） | 浏览器手里那些空闲连接在中间（休眠、换网、NAT 回收、tailscale 重连）已经死了，服务端原来也永不回收（没设 IdleTimeout），复用死连接发出的第一个请求要等内核重传超时 | 已修：服务端 `IdleTimeout=60s` 主动回收；WS 客户端按设计 15 节每 25s 心跳、45s 收不到任何帧即判死重连，回前台/恢复网络立刻验活。若仍慢，看是不是标签页被浏览器回收后正在整页重载（静态资源已加长期缓存头） |

`install.sh` 已能自动拦前两条（启动门禁预检）与第三条（secret 缺失/分家
告警）；报错里的修复命令可直接复制。

## 开发

```bash
make deps          # 装工具链（Termux 走 pkg，Linux 走 apt）
make test          # Go 双构建标签 + 前端 vitest
make build-debug   # 带日志的调试构建 → bin/litepanel-debug
make web && make build
```

Termux 上的开发实例（dev/ 下自成一体，与仓库源码隔离）：

```bash
./bin/litepanel-debug -config dev/acc.toml &   # 见 dev/acc.pid
python3 dev/settings_e2e.py                    # 设置模块 23 项真机回归
```

## 仓库结构

```
cmd/litepanel/        入口与装配层（tag 分文件：debug/release 行为差异）
internal/<domain>/    api auth config download filemgr metrics quickcmd
                      service settings store terminal termws upload ws logx webdist
web/                  Vue3 + Pinia + vitest；产物嵌进 internal/webdist/dist
deploy/               systemd 单元、配置模板、install.sh
tools/                make smoke / smoke-restart / 证伪脚本
```

发布构建（`-tags release`，默认）：零日志落盘、stderr 仅 R4 两类例外
（启动失败摘要）；`-tags debug` 才往 stderr 打运行日志。
两套标签的测试都在 `make test` 里。
