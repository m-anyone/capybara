package diagnostics

// 动作和原因使用固定代码. 展示文本由服务端生成, 读取系统日志时也使用相同的白名单.
var actions = map[string]string{
	"service.settings": "读取服务设置", "service.port": "修改运行端口",
	"service.updates": "查询更新进度", "service.update": "更新服务", "service.check": "检查更新",
	"service.download": "下载更新", "service.restart": "重启服务",
	"service.recover_old": "升级中断后恢复原版本", "service.recover_new": "升级中断后完成新版本迁移",
	"service.cleanup": "清理升级临时文件", "service.recovery": "恢复中断的升级",
	"service.debug": "设置调试模式",
	"service.start": "启动服务", "service.stop": "停止服务", "service.fatal": "服务运行", "service.shutdown": "记录关机",
	"service.logs": "读取日志", "service.debug_on": "开启调试模式", "service.debug_off": "关闭调试模式",
	"auth.login": "登录", "auth.logout": "退出登录", "auth.session": "验证会话",
	"system.status": "读取设备状态", "system.hostname": "修改设备名", "system.timezone": "设置时区", "system.zones": "读取时区",
	"system.uci": "执行 UCI 脚本", "system.export": "导出卡皮巴拉配置", "system.preview": "预览卡皮巴拉配置", "system.restore": "恢复卡皮巴拉配置",
	"system.rollback": "回滚卡皮巴拉配置", "system.settings": "更新服务设置",
	"devices.list": "读取连接设备", "devices.note": "修改设备备注", "devices.limits": "查询设备限速", "devices.limit": "设置设备限速", "devices.refresh": "同步限速规则",
	"wifi.ap": "WiFi 热点启动", "wifi.ap_2g": "2.4 GHz WiFi 启动", "wifi.ap_5g": "5 GHz WiFi 启动", "wifi.ap_6g": "6 GHz WiFi 启动",
	"wifi.radio": "修改无线网卡配置",
	"wifi.list":  "读取 WiFi", "wifi.add": "添加 WiFi", "wifi.delete": "删除 WiFi", "wifi.edit": "修改 WiFi 名称或密码",
	"wifi.enable": "启用 WiFi", "wifi.disable": "停用 WiFi", "wifi.bands": "修改 WiFi 频段", "wifi.access": "修改 WiFi 访问权限", "wifi.update": "更新 WiFi",
	"wifi.commit": "提交无线配置", "wifi.reload": "重载无线配置", "wifi.rollback": "回滚无线配置", "wifi.network_rollback": "回滚 WiFi 网段",
	"wifi.journal": "保存 WiFi 操作进度", "wifi.recover": "恢复中断的 WiFi 配置", "wifi.retain": "保留已有 WiFi 网段", "wifi.cleanup": "清理未引用的 WiFi 网段",
	"hosts.list": "读取自定义 Host", "hosts.save": "保存自定义 Host", "hosts.reload": "重载 DNS", "hosts.rollback": "回滚 Host 配置",
	"traffic.read": "读取流量统计", "traffic.status": "查询流量服务状态", "traffic.setup": "安装并启用流量服务",
	"traffic.archive": "读取历史流量", "traffic.reset": "重置设备流量统计",
	"traffic.install": "安装 nlbwmon", "traffic.update": "更新软件包索引", "traffic.configure": "配置 nlbwmon", "traffic.enable": "设置 nlbwmon 自启", "traffic.start": "启动 nlbwmon",
	"reboot.manual": "请求立即重启", "reboot.save": "保存重启计划", "reboot.read": "读取重启计划", "reboot.history": "读取开关机记录", "reboot.migrate": "迁移重启计划到 cron", "reboot.scheduled": "定时重启", "reboot.check": "检查重启计划",
	"http.request": "处理接口请求", "http.panic": "处理异常请求", "speed.test": "局域网测速",
}
var results = map[string]string{
	"skipped": "已跳过",
	"started": "已开始", "success": "成功", "failed": "失败", "retry": "等待重试", "recovered": "已恢复", "rejected": "被拒绝", "slow": "耗时较长", "suppressed": "重复异常已合并",
}
var reasons = map[string]string{
	"wifi_storage": "WiFi 操作记录或配置文件读写失败",
	"setup_failed": "无线网卡启动重试已用尽", "radio_down": "无线网卡未运行", "ap_missing": "找不到热点接口",
	"ap_disabled": "热点服务已停用", "config_changed": "运行配置与当前设置不一致",
	"busy":       "系统忙",
	"no_release": "暂无公开版本", "rate_limit": "GitHub 请求次数过多", "release": "发布文件无效",
	"verification": "更新文件校验失败", "storage": "写入更新文件失败", "network": "连接 GitHub 失败", "restart": "新版本启动失败",
	"management":    "管理端口防火墙安装或核验失败",
	"not_installed": "流量服务未安装", "stopped": "流量服务未运行", "daily": "流量统计周期需要调整",
	"archive_list": "归档列表或重置记录暂时无法读取", "archive_day": "部分日期的归档暂时无法读取",
	"timeout": "操作超时", "canceled": "操作已取消", "command": "系统命令执行失败", "invalid": "参数无效", "conflict": "配置冲突", "response": "系统响应异常", "unavailable": "服务暂时不可用", "rollback": "回滚失败",
	"unauthorized": "身份验证失败", "forbidden": "请求来源或权限校验失败", "limited": "请求过于频繁", "large": "数据超出限制", "method": "请求方法无效", "missing": "接口不存在",
	"install": "安装失败", "config": "配置失败", "start": "启动失败", "unknown": "未知错误", "database": "数据库操作失败", "listener": "监听失败", "clock": "读取系统时间失败", "incompatible": "配置不兼容", "shared": "WiFi 与有线 LAN 共用网段",
}
