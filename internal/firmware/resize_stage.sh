# 本文件只装入 sysupgrade 的临时内存盘. 固件路径和参数由服务端校验后写入.
# 保存系统原有的写入和配置恢复顺序, 在两者之间处理已卸载的新 ext4.
[ "$IMAGE" = "$cb_image" ] || return 0
[ "$UPGRADE_OPT_SAVE_PARTITIONS" = 1 ] || return 0

cb_offline() {
	local node="/sys/class/block/${cb_dev##*/}"
	[ -b "$cb_dev" ] &&
	[ "$(cat "$node/dev")" = "$cb_id" ] &&
	[ "$(cat "$node/partition")" = 2 ] &&
	[ "$(cat "$node/start")" = "$cb_start" ] &&
	[ "$(cat "$node/size")" = "$cb_sectors" ] &&
	[ ! -d "/sys/fs/ext4/${cb_dev##*/}" ] &&
	awk -v dev="$cb_id" '$3 == dev { exit 1 }' /proc/self/mountinfo
}

cb_matches_image() {
	local digest
	digest="$(dd if="$cb_dev" bs=512 count="$cb_count" 2>/dev/null | /bin/busybox sha256sum)"
	[ "${digest%% *}" = "$cb_digest" ]
}

cb_check() {
	local status=0
	"$tools/usr/sbin/e2fsck" -fp "$cb_dev" || status=$?
	[ "$status" -le 1 ]
}

cb_resize() (
	local tools="${cb_image%/*}/tools"
	export LC_ALL=C LD_LIBRARY_PATH="$tools/lib:$tools/usr/lib"
	cb_check &&
	"$tools/usr/sbin/resize2fs" "$cb_dev" "$cb_blocks" &&
	cb_check &&
	"$tools/usr/sbin/e2fsck" -fn "$cb_dev" &&
	[ "$(hexdump -s 1028 -n 4 -e '1/4 "%u"' "$cb_dev")" = "$cb_blocks" ]
)

platform_do_upgrade() {
	# 重新载入平台函数后调用原生实现. 先用新分区的完整摘要确认写入成功.
	. /lib/upgrade/platform.sh
	platform_do_upgrade "$@" || return 1
	if ! cb_offline || ! cb_matches_image; then
		v "Capybara: root partition mismatch, skipping resize"
		return 1
	fi
	v "Capybara: resizing offline ext4 on $cb_dev to $cb_blocks blocks"
	if cb_resize; then
		sync
		v "Capybara: verified ext4 capacity ($cb_blocks blocks)"
		return 0
	fi
	# 配置仍在独立备份中. 发生故障时仅恢复本次镜像中的原始根分区, 再由系统复制备份.
	v "Capybara: resize failed, restoring original firmware root"
	cb_offline || return 1
	get_image_dd "$cb_image" of="$cb_dev" ibs=512 obs=1M skip="$cb_start" count="$cb_count" conv=fsync
	cb_matches_image || { v "Capybara: root restore verification failed"; return 1; }
	v "Capybara: original firmware root restored"
}
