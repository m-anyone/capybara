# Capybara

面向 OpenWrt 的路由器管理界面. 用 OpenWrt 的 root 密码登录, 在状态页查看设备和网络信息, 查看连接设备, 管理 WiFi, 配置迁移, 系统设置, 定时重启和自定义 host. Go 将 React, TypeScript 和 HeroUI 前端嵌入一个 Linux ARM64 可执行文件.

## 本机调试

在 UTM 中启动 `Capybara`. 虚拟机使用 [OpenWrt 25.12.6 ARM64 通用镜像](https://downloads.openwrt.org/releases/25.12.6/targets/armsr/armv8/), 分配 2 个 CPU 核心, 1 GiB 内存和 1 GiB 磁盘. 两块 VirtIO 网卡分别连接虚拟 LAN 与 NAT 出口. 以下端口只绑定到 Mac 的 `127.0.0.1`.

| 用途 | Mac 入口 | 虚拟机端口 |
| --- | --- | --- |
| Capybara | [打开管理界面](http://127.0.0.1:8080/) | 8080 |
| LuCI | [打开 OpenWrt](http://127.0.0.1:8081/) | 80 |
| SSH | `make ssh` | 22, 由本机 2222 转发 |

在项目根目录执行 `make copy-password` 将虚拟机的初始 root 密码复制到剪贴板. Capybara 和 LuCI 共用该系统账户. 在 OpenWrt 修改密码后, 请使用新密码登录.

虚拟机的初始密码以明文保存在 `~/Library/Application Support/Capybara/OpenWrt/root-password.txt`, 权限为 `0600`. 同一目录保存这台虚拟机的 SSH 密钥和已核对的 `known_hosts`. SSH 采用密钥认证. 初始密码文件用于首次登录, 后续可按需移入密码管理器.

## 状态页

登录后默认进入左侧菜单的 "状态". 各页共用右侧页头, 点击标题左边的按钮可以展开或收起侧栏. 窄屏默认显示图标. 菜单底部可退出登录.

右侧显示最近一次成功获取的数据. 自动刷新默认开启, 每 5 秒更新一次. 离开状态页或切到后台时暂停, 返回状态页或重新开启时立即刷新. 开关偏好由当前浏览器按站点保存在 localStorage. 关闭后可点击 "刷新" 手动更新. 两种刷新方式都通过旋转图标显示进度.

## 连接设备

在 "连接设备" 页选择全部, WiFi 或有线. 可以按设备名, MAC, IP 地址或备注搜索. 点击设备行展开接口, 地址, 速率和流量统计, 无线设备还会显示系统提供的 SSID, 当前连接频段, 信号强度和连接时长. 列表每 10 秒刷新, 可点击页头手动刷新. 点击 "添加备注" 或铅笔按钮保存单行备注, 最多 64 个字符, 留空保存可删除.

设备列表实时合并 hostapd 和 iwinfo 的无线关联, LAN 网桥转发表与邻居表, 再用系统主机名和 DHCP 租约补充信息. 有线设备的显示受网桥学习和老化时间影响. SQLite 的 `device_notes` 只保存关联用的 MAC 和用户填写的备注. 设备切换随机 MAC 后会作为新设备显示.

### 可选流量统计

[OpenWrt 的 nlbwmon](https://github.com/jow-/nlbwmon) 负责按设备计数和保留历史. 缺少该服务时可以继续使用设备列表和备注. 展开设备后按提示点击 "安装并启用", "启动服务" 或 "切换为按天统计". 仅点击后才通过系统包管理器和启动脚本操作, 进度可在页面查看. 切换周期时保留原归档目录, 为每日归档选择新目录.

新装时使用 2 秒采样, 每小时写入磁盘, 开机启动, 每日归档保存到 `/etc/nlbwmon-data` 或 `/etc/nlbwmon-daily`. `database_generations=0` 保留全部历史, 需要留意磁盘空间. 已按日配置的服务沿用其采样和保留策略. 页面从相邻两次读取的字节差值计算速率. 只有展开的设备会查询流量, 页面隐藏时暂停.

"当天", "三天", "七天", "三十天" 均包含当前统计周期. 本机版本的 [固定日周期](https://github.com/jow-/nlbwmon/blob/master/timing.c#L130-L148) 从 UTC 零点开始, 上海时区为 08:00. "累计" 合并当前周期和系统现存的每日归档. 数值以 nlbwmon 实际计入的网络流量为准, 同网段直连流量及绕过连接跟踪的流量可能缺失.

### 设备限速

在 "连接设备" 中展开一台设备, 选择 "设置限速". 上传和下载分别填写 Mbps, 支持三位小数, 0 或留空表示该方向不限速. 点击 "取消限速" 清除两项设置.

按 MAC 在 `/etc/config/capybara` 保存最多 256 条 UCI 限速设置, 随 OpenWrt 配置包迁移. 使用 [nftables 的 netdev 钩子](https://netfilter.org/projects/nftables/manpage.html#lbAF) 在内网逻辑接口上对 IPv4 和 IPv6 合并限速, 单独维护 `netdev capybara_limits` 表. 启动时应用, 每 30 秒检查接口及规则变化. 设备随机更换 MAC 后视为新设备.

限速使用令牌桶丢弃超额的数据包, 允许短时突发. 覆盖经过内网逻辑接口的流量, 包括访问路由器自身的流量. 同网段直连流量和部分经过 [流量分载](https://docs.kernel.org/networking/nf_flowtable.html) 的流量可能绕过限速. 测试时可先使用第二台终端, 保持管理连接畅通.

## WiFi

"WiFi" 页读取 OpenWrt 的 `/etc/config/wireless`. [GL-MT6000](https://www.gl-inet.com/products/gl-mt6000/) 有 2.4 GHz 和 5 GHz 两个频段. 新增时选择一个频段或同时选择两个, 填写 1 到 32 个 UTF-8 字节的名称和 8 到 63 个可打印 ASCII 字符的密码. 双频合一共用名称, 密码和网段, 终端自行选择连接频段. 在频段旁点击铅笔可调整普通加密热点的频段. 双频 WiFi 的删除和权限设置同时作用于两个频段.

点击 WiFi 名称旁的铅笔可以修改名称和密码. 新密码留空时保留原密码. 双频合一的 WiFi 同时更新两个频段, 保留启用状态, 网段和访问权限. 保存后请使用新名称和密码重新连接. 开放网络设置密码后使用 WPA2 加密 (6 GHz 使用 WPA3), 自定义认证的密码由 LuCI 管理.

新增 WiFi 时默认启用. 关闭 "启用 WiFi" 可先保存设置. 在列表的 "启用" 列点击开关并确认, 即可停用或重新启用单个 WiFi. 双频合一的两个频段同时切换. 停用会断开已连接的设备, 保留密码, 网段和三项访问权限. 停用时可以调整频段, 再次启用时生效. 正在通过该 WiFi 管理路由器时, 请先切换到有线 LAN 或其他可访问管理页的 WiFi.

列表每 10 秒读取一次连接设备数. 通过 netifd 定位无线接口后, 从 hostapd 或 iwinfo 获取当前关联的客户端, 在同一个 WiFi 内按 MAC 去重. 0 台表示已知为空, 读取中的缺失值用 "-" 表示.

每个新 WiFi 使用独立的 IPv4 /24 网段, 网桥, DHCP 地址池和 [OpenWrt fw4](https://github.com/openwrt/firewall4/blob/master/root/usr/share/firewall4/templates/ruleset.uc) 区域. 各个 WiFi 之间的转发默认拒绝. 同一个 WiFi 内的设备可以互访. 权限分别设置, 更改开关保持原有网段.

| 权限 | 新建默认值 | 开启后的效果 |
| --- | --- | --- |
| 公网 | 开 | 允许通过 WAN 访问公网 |
| 有线 LAN | 关 | 允许此 WiFi 与有线 LAN 双向访问 |
| 管理页 | 关 | 允许通过路由器的 IPv4 地址访问卡皮巴拉 (默认 8080) 和 LuCI (80, 443), 仍需登录 |

有线管理沿用 OpenWrt 的 LAN 访问规则. 更改卡皮巴拉的 `-listen` 端口后, 请通过有线 LAN 重新保存各 WiFi 的管理页权限. DHCP 和 DNS 对各个 WiFi 可用. 防火墙开关控制新连接, 已建立连接可能持续到会话结束. 切换网段, 删除热点或关闭管理页前建议先通过有线 LAN 登录.

已有共享网络保留原有设置, 点击 "启用独立网段" 可逐个迁移. 迁移沿用原公网权限, 有线 LAN 和管理页默认关闭, 设备需要重新获取 IP. 先迁移仍桥接 LAN 的 WiFi, 再开启有线 LAN 互访. 自定义网络按系统规则管理. WiFi 配置随 OpenWrt 备份迁移. 实际无线广播和互访需要在有无线硬件的设备验证.

## 测速

点击 "测速" 页的 "开始测速" 测量当前浏览器与路由器服务之间的连接质量. 预热后测量 7 次 HTTP 往返时间, 以中位数显示延迟, 以相邻两次的绝对差的平均值显示延迟波动. 下载和上传速率分别按实际传输量与耗时计算. 测试会短暂占用局域网带宽. 点击 "停止测速" 或切换菜单均可中止测试. 虚拟机或前端代理的结果包含端口转发或代理的开销.

## 系统

在 "系统" 页点击设备名右侧的 "编辑". 主机名使用 1-63 个英文字母, 数字或连字符 (-), 首尾使用英文字母或数字. 保存后立即更新 OpenWrt 运行时主机名和 `/etc/config/system` 的 hostname. 设备名在状态页只读展示.

点击 "系统时区" 右侧的 "编辑", 搜索并选择路由器提供的时区. 保存时更新 OpenWrt 的 `zonename` 和 `timezone` 并重新加载 system 服务. 时间来自路由器, 计划会跟随新时区执行. 时区列表依赖 LuCI 的 `getTimezones` 接口.

### 配置迁移

在 "系统" 页的 "配置迁移" 中分别导出两份文件. 在目标机选择对应的 "导入", 核对预览后确认. 操作前先导出目标机当前配置. 仅在可信管理网络或 HTTPS 连接下传输来自可信来源的备份, 文件应妥善加密保管.

- **卡皮巴拉配置** 使用版本化 JSON (上限 4 MiB), 适合跨机型迁移. 内容为设备名, 时区, 卡皮巴拉管理的自定义 host, 全部设备备注, 重启计划, 会话有效期和数量上限. 导入会替换这些配置, 包括使用空列表清空已有记录. 登录凭据, 会话和运行历史保留在各自设备. 应用设置使用 SQLite 事务, 失败时尝试按逆序还原已应用的系统变更.
- **OpenWrt 配置** 使用 [sysupgrade](https://github.com/openwrt/openwrt/blob/openwrt-25.12/package/base-files/files/sbin/sysupgrade) 生成 tar.gz (压缩及解压后各限 16 MiB). 仅接受本页面导出的归档, 校验板型标识, 平台, 固件主次版本和目标机的备份清单. 包含系统清单中符合条件的 /etc 普通文件, 例如网络, WiFi, 防火墙, 账号, SSH 私钥和自定义脚本. 会过滤卡皮巴拉数据库目录及系统临时生成的停用服务脚本. 设备标记只用于判断兼容性, 备份为明文内容的压缩包.
- 同机型完整迁移时, 先安装匹配的固件, 卡皮巴拉及所需软件包, 恢复 OpenWrt 配置并手动重启, 再使用备份中的管理地址和 root 密码登录并导入卡皮巴拉配置. 两份文件中的设备名, 时区和自定义 host 以最后一次导入为准. 重新核对 SSH 主机密钥和服务的开机启动状态. 跨机型 (例如 UTM 到 MT6000) 使用卡皮巴拉 JSON 文件.

## 重启计划

进入左侧的 "重启计划", 设置重启时间和重复日期, 打开启用开关后点击 "保存". 支持每天或每周任选一天至七天, 使用 OpenWrt 本地时间, 精确到分钟. 页面显示路由器时间和已保存计划的下次执行时间. 关闭开关后点击 "保存" 可以暂停计划并保留时间和日期.

初始计划为每天 04:00, 默认关闭. 计划存放在 SQLite 的 `reboot_plan` 表中, 由卡皮巴拉后台服务执行, 关闭浏览器后仍然有效. 服务从下一个整分钟开始检查, 每个匹配的本地分钟最多请求一次重启. 重启会短暂中断网络连接.

点击页头的 "立即重启" 并选择 "确认重启", 卡皮巴拉会立即请求 OpenWrt 重启. 此操作独立于定时计划. 重启期间网络会短暂断开, 页面只发送一次重启请求, 随后检查设备是否恢复.

"最近开关机记录" 展示本次开机和最近 9 个已结束的运行周期. 本次直接读取内核启动时间, 校时或更换时区后重新打开页面即可获得最新值. 这台 OpenWrt 的 `/var/log/wtmp` 位于内存文件系统, 重启后会清空. 系统执行正常重启或关机时, `shutdown` 钩子将即将丢失的开机时间和进入关机流程的时间存入 SQLite. 历史时间按记录时的路由器时区显示. 历史从安装该功能后开始积累, 仅覆盖执行过关机钩子的周期.

## 自定义 host

在 "自定义 host" 页添加, 编辑或删除主机名与 IP 地址的映射. 例如将 `nas.lan` 指向 `192.168.1.10`. 支持单个主机名或 ASCII 域名, 每段 1-63 字符, 全长最多 253 字符, 首尾为字母或数字, 中间支持连字符, 最后一段至少含一个非数字字符. 域名统一转为小写并去掉末尾的点. 每个名称可分别添加一条 IPv4 和一条 IPv6 记录, 共支持 256 条.

保存后, 卡皮巴拉在 `/etc/config/dhcp` 中维护标记为 `capybara=host-v1` 的全局 `domain` 条目并重新加载 dnsmasq. 遇到同名现有记录时提示冲突. 使用路由器 DNS 的 WiFi 和有线客户端共享映射. 已缓存的结果需要等待过期或刷新客户端 DNS 缓存, 使用独立 DNS 或加密 DNS 的客户端可能绕过路由器解析.

## 开发

工具链为 Go 1.25+, Node.js 24 (nvm), npm, Make 和 Python 3. 在项目根目录执行以下命令.

```sh
nvm use
make dev
```

Vite 会在终端显示开发地址, 默认是 [127.0.0.1:5173](http://127.0.0.1:5173/). 页面支持热更新, `/api` 转发到虚拟机内运行的 Go 服务.

| 命令 | 用途 |
| --- | --- |
| `make dev-wifi` | 启动独立的本地 WiFi 模拟页 |
| `make test` | 构建前端, 运行前端测试, Go 竞态测试, go vet 和部署脚本测试 |
| `make build` | 生成 `build/capybara-linux-arm64` |
| `make deploy-dev` | 构建并更新 UTM 中的程序和 procd 脚本, 启用自启并检查运行状态 |
| `make logs` | 查看虚拟机中 Capybara 的实时日志 |
| `utmctl status Capybara` | 查看虚拟机状态 |
| `utmctl start Capybara` | 启动已关机的虚拟机 |

构建时会自动安装锁文件中的前端依赖. 单独执行 `go test ./...` 前先运行 `make web`, 生成 Go 嵌入的 `web/dist` 目录.

### 发布版本

在 `mebtte/capybara` 仓库为包含源码和[发布工作流](.github/workflows/release.yml)的提交新建 `x.y.z` 格式的标签, 例如 `1.2.3`. 三段均为十进制数字. GitHub Actions 执行 `make test build`, 成功后创建同名 GitHub Release, 自动生成发布说明并附上 `capybara-linux-arm64`.

侧边栏展开时, "卡皮巴拉" 下方显示发布标签. 本地执行 Make 命令时使用当前提交上最高的 `x.y.z` 标签, 缺少匹配标签时显示 "开发版".

### 本地调试 WiFi

在项目根目录执行 `nvm use` 和 `make dev-wifi`, 打开 [本机 WiFi 模拟页](http://127.0.0.1:5174/). 开发服务器只监听回环地址. 模拟页与正式页面使用同一套表单和校验, 模拟 MT6000 的 2.4 GHz 和 5 GHz 无线设备, 初始提供一条双频 WiFi 和一条单频 WiFi. 数据只在当前标签页的内存中, 使用测试密码即可. 刷新页面或点击 "重置" 还原示例, "模拟无无线设备" 用于查看空状态.

[UTM 上的 WiFi 页](http://127.0.0.1:8080/#wifi) 读取虚拟机内的真实 UCI 配置. 网络重载, 无线广播和客户端访问公网的实际效果需要在有无线硬件的 OpenWrt 设备验证.

## 本地配置与会话

SQLite 文件位于 OpenWrt 的 `/etc/capybara/capybara.db`. 首次运行自动创建目录 (0700) 和数据库 (0600), 由 root 持有. 在项目目录通过 `make ssh` 登录调试虚拟机后, 可执行以下命令.

```sh
# 查看当前设置
capybara config

# 设置新登录的会话有效期和数量上限
capybara config -session-ttl 72h -max-sessions 64
```

- 会话默认从登录时起有效 3 天 (259200 秒). 支持 1 分钟至 72 小时的整秒值. 同时有效的会话默认为 64 个, 可设为 1 至 1024 个.
- 修改配置后下次登录自动使用新值. 刷新页面, 更新程序和重启都沿用原到期时间. 登出时删除当前会话. 修改 root 密码或锁定账号后, 原会话在下次访问时失效.
- 设备名, 时区, DNS 映射和当前运行状态以 OpenWrt 为准. `settings` 表保存卡皮巴拉自身的配置. `sessions` 表保存随机 Cookie 的摘要, 绑定当前 root 凭据的校验值, 签发和到期时间. root 密码由 OpenWrt 管理. 普通状态读取只查询数据库, 登录时回收过期记录.
- 初次从内存会话版本升级时需要重新登录一次. 数据库位于虚拟机持久磁盘, 刷写固件和恢复快照前应单独评估数据保留范围.
- 可用全局参数 `-db` 指定其他数据库文件. 请使用当前用户专有的目录, 例如 `capybara -db /etc/capybara/capybara.db config`.

## 运行机制

- `web/src` 管理登录, 会话恢复, 共用布局, 状态, 连接设备, 系统, 重启计划和自定义 host 页面. `web/public` 存放本地 SVG 插图.
- `internal/server` 处理 `/api/session`. 用 POST 登录, GET 查询状态, DELETE 登出. 通过 `PUT /api/session/hostname` 修改主机名, 通过 `GET` 和 `PUT` 访问 `/api/session/timezone`, `/api/session/hosts` 和 `/api/session/reboot-plan`. 通过 `GET /api/session/power-history` 查询开关机记录, 通过 `POST /api/session/reboot` 请求立即重启. 写请求需要 `X-Capybara-Request: 1`. Cookie 使用 HttpOnly 和 SameSite=Strict, 有效期与 SQLite 中的会话一致.
- `internal/openwrt` 先确认本机 root 已设置密码, 再由 `http://127.0.0.1:80/ubus` 上的 rpcd 校验. 登录时仅借助 rpcd 校验密码. 后续请求通过卡皮巴拉的持久会话校验后, 用本机 ucode 和 ubus 查询设备状态.
- `GET /api/session/devices` 读取设备并合并备注, `PUT` 按 MAC 保存备注. `GET /api/session/device-traffic?mac=...` 读取流量汇总. `POST /api/session/traffic-setup` 启动可选安装或启用任务, `GET` 查询进度.
- `/api/session/device-limits` 通过 GET 查询限速列表及生效状态, PUT 按 MAC 写入一条规则. 速率使用整数 Kbps.
- `/api/session/wifi` 通过 GET 读取, POST 新增, PUT 改变公网策略, DELETE 删除. 仅通过标准输入传递无线密码.
- `/api/session/config` 和 `/api/session/openwrt-backup` 使用 GET 下载, POST 预览, PUT 导入. OpenWrt 请求均携带同源标记, 写入需额外的确认头. `internal/backup` 校验并重打包原生归档.
- `internal/reboot` 按路由器本地时间匹配计划, 先在 SQLite 记录执行时间, 再请求 OpenWrt 的 `ubus call system reboot`.
- `deploy/capybara.init` 让 procd 以 root 运行 `/usr/bin/capybara`, 日志接入 logread. `deploy/install.sh` 的目标固定为本机 UTM 的 SSH 端口.

当前 HTTP 入口用于本机虚拟网络调试. 向真实局域网开放管理服务前, 应启用 HTTPS 并限制管理网段. Wi-Fi, 物理网口和硬件加速需要在 MT6000 上验证.
