// Package firmware 通过 OpenWrt 自带的设备信息, owut 和 sysupgrade 更新系统固件.
package firmware

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"time"
)

const (
	owut       = "/usr/bin/owut"
	sysupgrade = "/sbin/sysupgrade"
	apk        = "/usr/bin/apk"
	opkg       = "/bin/opkg"
)

// Identity 只在服务端比较, 包含会改变固件选择的本机信息.
type Device struct {
	Current                          string
	Identity                         string
	NeedsSetup                       bool
	Unsupported                      string
	target, board, rootfs, imageType string
	root                             rootFS
}

// RootBytes 记录升级前的实际文件系统大小, 分区设备和位置由服务端保管.
func (d Device) RootBytes() uint64 { return d.root.Bytes }

// 浏览器只接收大小和版本. 安装依据是已校验的本机文件和下载时的设备快照.
type Image struct {
	Version string
	Size    int64
	device  Device
	path    string
	lock    *os.File
	digest  [sha256.Size]byte
	resize  *resizePlan
}

type Client struct {
	SaveTraffic func(context.Context) error
	root        string
	http        *http.Client
	run         func(*exec.Cmd) error
	snapshot    func(context.Context, *os.File) error
}

func New(snapshot func(context.Context, *os.File) error) *Client {
	return &Client{
		root: "/", run: (*exec.Cmd).Run, snapshot: snapshot,
		http: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type problem string

func (p problem) Error() string { return string(p) }

const (
	errBoard    problem = "读取 OpenWrt 设备信息失败, 请检查 ubus 后重试"
	errChanged  problem = "设备或软件包已变化, 请重新检查更新"
	errSetup    problem = "安装 owut 失败, 请检查软件源和可用空间后重试"
	errReleases problem = "获取 OpenWrt 版本列表失败, 请检查网络和系统时间后重试"
	errBranch   problem = "官方更新列表中缺少当前稳定分支, 请在 OpenWrt 官网核对版本"
	errDownload problem = "固件构建或下载失败, 请检查网络和临时空间, 运行 owut check 查看软件包兼容性"
	errQueue    problem = "OpenWrt 官方固件构建队列已满, 请稍后重新检查并下载"
	errVerify   problem = "固件校验失败, 请核对设备型号和版本后重新下载"
	errSpace    problem = "路由器临时空间不足, 请释放 /tmp 空间后重试"
	errStorage  problem = "固件临时文件异常, 请检查 /tmp 后重试"
	errBackup   problem = "备份失败, 请检查卡皮巴拉安装目录和 OpenWrt 配置后重试"
	errBusy     problem = "已有系统升级备份, 请核对 /tmp/sysupgrade.tgz 后重试"
	errInstall  problem = "OpenWrt 启动升级失败, 请检查系统日志和设备状态"
)

// 仅向页面返回固定说明, 保护命令输出中的本机配置.
func Message(err error) string {
	var p problem
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "操作超时, 请检查设备状态后重试"
	case errors.As(err, &p):
		return string(p)
	default:
		return "OpenWrt 更新失败, 请检查设备状态后重试"
	}
}
