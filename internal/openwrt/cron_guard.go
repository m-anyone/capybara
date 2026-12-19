package openwrt

import "capybara/internal/rebootlock"

// cron 只执行固定的单行命令. 独立进程在重启命令返回前持有锁, 锁冲突时立即跳过.
// 使用 logd 的进程标签和卡皮巴拉日志格式, 供服务恢复运行后读取.
const scheduledCommand = `/usr/bin/ucode -e '` +
	`let fs=require("fs"), f=fs.open("` + rebootlock.Path + `","a",0600); ` +
	`if (f && f.lock("xn")) exit(system("/sbin/reboot")); ` +
	`let log=fs.popen("/usr/bin/logger -p user.info -t \"capybara[$$]\"","w"); ` +
	`log.write({time:trim(fs.popen("/bin/date -u -Iseconds","r").read("all")),level:"WARN",` +
	`module:"reboot",action:"reboot.scheduled",result:"skipped",reason:f?"busy":"unavailable"}); log.close();'`
