# OpenWrt 服务与中断恢复

## 服务与文件布局

[procd 脚本](../deploy/capybara.init)以 root 身份运行 `/usr/bin/capybara`. 卡皮巴拉的持久文件集中在 `/opt/capybara`, 原来的命令和系统入口通过符号链接访问.

| 实际位置 | 用途 | OpenWrt 入口 |
| --- | --- | --- |
| `/opt/capybara/capybara` | 主程序 | `/usr/bin/capybara` |
| `/opt/capybara/init.d/capybara` | procd 服务脚本 | `/etc/init.d/capybara` |
| `/opt/capybara/data/` | SQLite 数据库, WiFi 恢复记录和更新快照 | `/etc/capybara` |
| `/opt/capybara/hooks/` | 管理入口和设备限速的独立脚本, nftables 规则和备份清单 | `/etc/hotplug.d/iface/`, `/etc/capybara-*.nft` 和 `/lib/upgrade/keep.d/` 中的对应文件 |

[安装目录迁移](../internal/layout)在启动检查, 数据库提交和更新文件清理完成后执行. 迁移沿用当前进程, 保留开机自启状态, 配置, 会话和历史记录. `/opt` 需要在开机时可用, 旧文件与目标目录需位于支持原子交换的同一文件系统. 迁移中断后从已完成的步骤继续, 遇到自定义启动脚本或路径冲突时保留现场.

卸载服务时移除受管的 procd 脚本和开关机链接, 保留程序, 数据和独立脚本. OpenWrt 继续管理 UCI 配置, cron 任务, 系统日志和 `/var/run` 中的临时文件. 系统固件升级的备份清单会同时保留独立网络脚本的入口和对应内容.

[设备代理](proxy.md)单独部署在 `/opt/capybara-proxy`. `/etc/init.d/capybara-proxy` 由 procd 管理, fw4 的 `capybara_proxy` include 和接口, DHCP 热插拔脚本负责重载. `config.json` 和 `template.json` 保存设置和内核模板, `data/` 保存订阅与规则缓存, `/var/run/capybara-proxy/config.json` 包含当前设备地址. `/lib/upgrade/keep.d/capybara-proxy` 登记升级保留项. 这些配置和备份含有订阅凭证, 应限制读取权限.

## 启动检查与恢复调度

启动时优先确认在线升级的程序和数据库, 管理入口及防火墙. 这些启动检查通过后, 再处理允许后台重试的任务. 单项设置由 SQLite 事务或 OpenWrt 自身的配置提交机制保证一致性.

[恢复任务](../internal/server/recovery_tasks.go)共用后台调度器. 每次重试先读取持久化记录或 OpenWrt 实际配置. 临时故障的重试间隔依次为 5, 10, 20, 40, 60 秒, 之后每分钟一次. 等待期间释放系统锁. 到期的互斥任务排队执行, 其余任务可独立恢复. 遇到人工修改或恢复记录异常时保留文件并记录冲突.

手动重试通过 [恢复接口](api.md#服务设置与恢复)提交任务 ID 和版本, 与自动重试共用恢复逻辑. WiFi 恢复和限速脚本见[网络配置与流量统计](network.md).

代理变更前写入 `/opt/capybara-proxy/transaction.json`, 启动或重载后确认控制器版本和网络配置. 中断后按阶段恢复原配置或继续清理旧文件. 设置页的恢复任务 ID 为 `proxy`.

## 系统参数

- 端口默认值为 8080. 变更时先检查 TCP 端口占用, 更新并核验管理防火墙和独立 WiFi 的受管规则, 再保存端口并切换监听. 失败时尝试恢复原有规则和端口.
- 主机名先写入并核对 `/etc/config/system`, 再更新运行名称. 命令超时后回读两处名称, 确认运行名称更新失败时核对原值并尝试撤销变更.
- 时区列表来自 LuCI 的 `getTimezones` 接口. 修改 `zonename` 和 `timezone` 后重载 system 服务. 有重启计划或流量归档任务时, 卡皮巴拉会在修改时区前记录 cron 的运行和自启状态, 仅重启原先正在运行的 cron. 重启失败时恢复原时区, 再核对定时任务服务和开机自启状态. 已停用的 cron 保持停用. 同一次开机期间, 服务重启后可通过 `/var/run/capybara-timezone.json` 继续恢复, 完成后清除记录.

## 状态采样

状态页默认每 5 秒刷新一次, 切换页面或将标签页转入后台时暂停. 浏览器在内存中保留最近 60 秒的 CPU, 内存和 WAN 速率读数. 曲线按实际刷新时间绘制, 上传和下载共用同一刻度. 连续两次刷新间隔超过 15 秒时, 从最新读数重新绘制.

| 指标 | 来源与计算方式 |
| --- | --- |
| WAN 速率 | 从 `/proc/net/dev` 读取接口收发字节数, 用相邻两次采样的差值除以实际时间间隔. 首次访问, 长时间暂停或接口重连后重新采样. |
| CPU | 从 `/proc/stat` 计算两次采样间的忙碌时间占比. 首次访问或暂停超过 15 秒后, 间隔 250 毫秒采样两次. |
| 内存 | 已用内存为总量减去可用内存 (`available`, 含可回收缓存). 可用内存缺失时以空闲内存 (`free`) 计算. |
| 根文件系统 | 从 `ubus call system info` 的 `root` 字段读取容量. |
| 局域网 | WiFi 按热点统计, 包含已停用的热点, 双频合一计为 1 个. 设备按 MAC 去重. |
| 局域网测速 | 预热后取 7 次 HTTP 往返时间的中位数作为延迟, 用相邻两次绝对差的平均值表示波动. 上下行速率按实际传输量与耗时计算. UTM 和 Vite 测量值包含转发开销. |

## 定时任务与重启保护

初始计划为每天 04:00, 默认关闭. 保存时只更新 `/etc/crontabs/root` 中由 `# BEGIN capybara-reboot-v2` 和 `# END capybara-reboot-v2` 标记的任务. 启用时启动 OpenWrt cron 并设置开机自启. 停用时将该任务注释, 保留日期, 时间和其它任务. 启动时卡皮巴拉会核对已有的受管计划, 仅替换完整匹配的旧版重启命令, 保留原来的时间, 星期, 启用状态和其它任务.

保存前在 cron 写锁内核对启用状态, 时间和重复日期. 两端提交相同计划时直接确认成功. 服务端为写入与核验预留 45 秒, 客户端最多等待 60 秒. 超时或断连后回读计划和 cron 状态.

卡皮巴拉在安装服务, 写入配置和更新程序期间持有 `/var/run/capybara-reboot.lock` 的共享锁. 手动和定时重启均需立即取得独占锁, 进程退出时由系统释放. 手动重启使用 `ubus call system reboot`. 系统忙时 cron 通过 ucode 跳过本次重启并用 logger 记录原因.

重启前将本次开机的运行秒数写入锁文件. 保护期间允许查询状态和日志, 暂停配置写入, 服务安装和在线升级. 命令失败或路由器再次开机时清空标记. 路由器持续在线时, 标记在 30 秒后失效.

本次开机时间取自内核. 调试虚拟机的 `/var/log/wtmp` 位于内存文件系统. 正常关机或重启时, `shutdown` 钩子把开机时间和进入关机流程的时间写入 SQLite, 历史按记录时的路由器时区显示.

## Capybara 版本切换

[程序更新](../internal/update)按三段数字比较 GitHub Release 版本. 正式版支持通过 `/usr/bin/capybara` 入口更新 Linux ARM64 程序, 程序属主需与运行用户一致. 可用 `ls -lnL /usr/bin/capybara` 核对实际文件的 UID. UTM 开发版通过 `make deploy-dev` 更新.

1. 按 [GitHub Release 的大小和 SHA-256 摘要](https://docs.github.com/en/rest/releases/releases#get-the-latest-release)校验压缩包, 提取 `capybara`.
2. 重新校验程序内容和构建版本, 等待当前请求结束, 保存 SQLite 快照, 再以原有参数启动候选版本.
3. 新版在一个 SQLite 事务中核对数据库结构和设置, 绑定端口, 核验管理入口并预检防火墙规则. 预检失败时回滚事务并启动原版本. 通过后原子替换 `/opt/capybara/capybara`, 同步安装目录, 更新管理脚本并核验规则, 最后提交事务.

写入新版程序前, 服务按解压后的实际大小检查可用空间. SQLite 快照和迁移日志各按当前数据库大小估算, 包含已有的 WAL 文件. 程序与数据库共用分区时合并计算, 分开存储时分别检查. 每个涉及的分区额外留出 4 MiB 供系统运行. 下载完成和确认重启时复查空间, 已写入的程序只计一次.

在线更新中途断电时, 下次开机由 OpenWrt 的 procd 启动卡皮巴拉. 服务根据数据库目录中的 `.owner` 记录, 带有 `.pending` 后缀的数据库快照和对应候选文件识别更新进度. 程序尚未切换时, 原版本通过 [SQLite 事务恢复](https://www.sqlite.org/atomiccommit.html#_rolling_back_incomplete_changes) 继续使用原库. 程序已经切换时, 新版本自动完成启动检查并清理更新记录. 恢复过程中再次断电, 下次启动会继续检查.

服务在开始写入下载文件和数据库快照前登记原文件, 写入完成后保存内容摘要. 启动候选程序, 切换版本和清理临时文件前都会复核文件. 发现文件被修改或同名替换时保留现场. 启动成功后清理快照和下载临时文件, 清理失败时仅重试剩余文件.

## OpenWrt 固件更新

使用默认数据库路径时, [固件更新接口](api.md#程序与固件更新)支持 OpenWrt 24.10 及以上正式版的同分支维护更新. 服务从[官方稳定版本列表](https://downloads.openwrt.org/.versions.json)查询版本, 按需通过 apk 或 opkg 安装 [owut](https://github.com/efahl/owut).

owut 将设备型号, 系统版本和软件包清单提交给 [OpenWrt 固件构建服务](https://sysupgrade.openwrt.org/), 请求适配设备的镜像. 后台任务报告排队与下载进度, 下载完成后核验版本, 设备, 文件系统和 SHA-256 摘要. 安装前复查镜像和软件包状态, 将程序, 自启入口, SQLite 快照, 旧版迁移备份和受管的 nlbwmon 流量历史合入 [sysupgrade](https://github.com/openwrt/openwrt/blob/openwrt-25.12/package/base-files/files/sbin/sysupgrade) 的系统配置备份, 再由 OpenWrt 安装固件并重启.

### 保留 ext4 根文件系统容量

从系统页升级使用标准 GPT 和 combined-efi 镜像的 `armsr/armv8` 设备时, 卡皮巴拉读取已挂载根分区的设备号, 位置和 ext4 总块数. 目标是升级前的文件系统容量, 包含元数据开销, 因此会略大于 `df -h /` 显示的净容量. 升级前仍建议在其他设备上保存备份, UTM 可在关机时克隆整机.

下载后核对镜像的分区表和文件系统. 如果镜像中的根文件系统更小, 在临时目录里用副本演练扩容并检查完整性. 优先复用本机的 `resize2fs` 和 `e2fsck`. 缺少工具的 apk 系统通过官方软件源安装到临时目录, opkg 系统可预先安装 `resize2fs` 和 `e2fsprogs`. 临时空间不足, 布局不兼容或演练失败时, 系统页提示原因并中止本次更新.

确认安装时复查设备, 容量, 工具和固件. 一次性脚本随 sysupgrade 内存盘运行, 在平台写入镜像后核对根分区已卸载, 位置及写入摘要, 然后离线扩展到原块数, 复查 ext4 并由系统继续恢复配置和重启. 分区边界保持原值. 如果扩容失败, 脚本会再次核对设备并尝试从已验证镜像还原原始根分区. 系统页重连时比对升级前后的容量, 容量不足或读取失败时给出提示.
