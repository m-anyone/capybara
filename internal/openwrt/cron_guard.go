package openwrt

import (
	"strconv"

	"capybara/internal/rebootlock"
)

// 旧版受管段仅用于启动时精确识别并替换命令.
const previousScheduledCommand = `/usr/bin/ucode -e '` +
	`let fs=require("fs"), f=fs.open("` + rebootlock.Path + `","a",0600); ` +
	`if (f && f.lock("xn")) exit(system("/sbin/reboot")); ` + previousSkipLog

// 仅用于识别带有旧版持久标记检查的受管计划. 升级后统一使用运行锁.
var previousTimedCommand = guardedCommand(`if(fs.stat("/etc/capybara-reboot.pending")) reason="busy"; else `)

// cron 独立执行单行命令. 持锁后以运行秒数检查和写入标记, 重启失败时立即清空.
// writefile 原地改写同一个 inode, 保留当前进程的独占锁.
var scheduledCommand = guardedCommand("")

func guardedCommand(check string) string {
	return `/usr/bin/ucode -e '` +
		`let fs=require("fs"),p="` + rebootlock.Path + `",f=fs.open(p,"a",0600),reason=f?"busy":"unavailable"; ` +
		`if(f && f.lock("xn")){ ` +
		`let s=fs.readfile(p),t=int(s),u=fs.readfile("/proc/uptime"),v=u && split(u,".")[0],n=int(v); ` +
		check + `if(s==null || !u || !(n>=0)) reason="unavailable"; ` +
		`else if(s=="" || !(t>=0 && t<=n && n-t<` + strconv.Itoa(rebootlock.PendingSeconds) + `)){ ` +
		`if(fs.writefile(p,v)==length(v)){ let rc=system("/sbin/reboot"); if(rc!==0) fs.writefile(p,""); exit(rc); } ` +
		`reason="unavailable"; }} ` +
		cronLog + `reason:reason}); log.close();'`
}

const previousSkipLog = cronLog + `reason:f?"busy":"unavailable"}); log.close();'`

// logd 使用与服务相同的进程标签和日志格式.
const cronLog = `let log=fs.popen("/usr/bin/logger -p user.info -t \"capybara[$$]\"","w"); ` +
	`log.write({time:trim(fs.popen("/bin/date -u -Iseconds","r").read("all")),level:"WARN",` +
	`module:"reboot",action:"reboot.scheduled",result:"skipped",`
