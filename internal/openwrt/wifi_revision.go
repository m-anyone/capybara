package openwrt

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"syscall"
	"time"
)

// 版本由本次进程随机密钥签发. 私有配置只经过专用本地通道, HTTP 和命令输出只有版本号.
var wifiRevisionKey = []byte(rand.Text())

func signWiFiRevisions(conn net.Conn) {
	defer conn.Close()
	// 每个热点独占一行, 流式处理大配置. 达到总上限或中途断开时只签发已完整接收的行.
	reader := bufio.NewReader(io.LimitReader(conn, maxResponse))
	mac := hmac.New(sha256.New, wifiRevisionKey)
	for {
		block, err := reader.ReadSlice('\n')
		mac.Write(block)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return
		}
		if _, err := io.WriteString(conn, hex.EncodeToString(mac.Sum(nil)[:16])); err != nil {
			return
		}
		mac.Reset()
	}
}

// 用单个匿名 socketpair 连接 ucode 的 fd 3, 让校验与提交读取同一份 UCI.
// 子进程和本地签发共用截止时间, 执行失败或取消时及时释放两端.
func (c *Client) runWiFiScript(ctx context.Context, script string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	syscall.ForkLock.RLock()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(pair[0])
		syscall.CloseOnExec(pair[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return errUnavailable
	}
	local, child := os.NewFile(uintptr(pair[0]), "wifi-local"), os.NewFile(uintptr(pair[1]), "wifi-ucode")
	defer child.Close()
	conn, err := net.FileConn(local)
	local.Close()
	if err != nil {
		return errUnavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return errUnavailable
	}
	go signWiFiRevisions(conn)
	return c.runUCIWithFiles(ctx, script, in, out, child)
}

// 按组核对两端配置, 忽略 UCI 全局序号和选项顺序. 连接数和运行状态在签发后采集.
const wifiRevisionCode = `
let verifier = fs.fdopen(3, "r+");
if (!verifier) exit(1);
function apRevision(entry) {
    let members = [];
    for (let s in groups[entry.id]) {
        let options = [];
        for (let key in sort(keys(s)))
            if (substr(key, 0, 1) !== ".") push(options, [key, s[key]]);
        push(members, [s[".name"], devices[s.device], options]);
    }
    let data = sprintf("%J\n", [entry, members]);
    if (verifier.write(data) !== length(data)) exit(1);
    verifier.flush();
    let version = verifier.read(32);
    if (length(version) !== 32) exit(1);
    return version;
}
`
