#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ ! -f "$1" ] || [ ! -s "$1" ]; then
    echo '用法: sh deploy/install.sh build/linux-arm64/capybara' >&2
    exit 1
fi

binary=$1
init=$(dirname "$0")/capybara.init
config="$HOME/Library/Application Support/Capybara/OpenWrt"
for path in "$config/id_ed25519" "$config/known_hosts" "$init"; do
    if [ ! -s "$path" ] || [ ! -r "$path" ]; then
        echo "请检查文件 $path" >&2
        exit 1
    fi
done

# 单次 SSH 传输. 启动脚本随命令发送, 标准输入专用于二进制数据.
size=$(wc -c < "$binary" | tr -d '[:space:]')
script=$(cat "$init")
sh -n "$init"
remote=$(cat <<'SH'
set -eu
umask 077
program=$(mktemp /usr/bin/.capybara.XXXXXX)
cat > "$program"
# 在目标目录校验并替换文件, 保持运行中的旧程序完整.
[ "$(wc -c < "$program")" -eq "$size" ] || exit 1
service=$(mktemp /etc/init.d/.capybara.XXXXXX)
printf '%s\n' "$script" > "$service"
chmod 755 "$program" "$service"
action=start
if [ -x /etc/init.d/capybara ]; then action=restart; fi
mv -f "$program" /usr/bin/capybara
mv -f "$service" /etc/init.d/capybara
/etc/init.d/capybara enable
/etc/init.d/capybara "$action"
sleep 2
if ! /etc/init.d/capybara running; then
    echo 'Capybara 启动失败, 请用 logread -e capybara 查看日志.' >&2
    exit 1
fi
echo 'Capybara 已在 OpenWrt 虚拟机中运行.'
SH
)

# 固定到 UTM 的回环端口, 仅信任该虚拟机的主机密钥.
ssh -T -F /dev/null -p 2222 -i "$config/id_ed25519" \
    -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes \
    -o "UserKnownHostsFile=\"$config/known_hosts\"" -o GlobalKnownHostsFile=/dev/null \
    -o StrictHostKeyChecking=yes -o ConnectTimeout=5 root@127.0.0.1 \
    "size=$size
script=\$(cat <<'CAPYBARA_INIT'
$script
CAPYBARA_INIT
)
$remote" < "$binary"
