#!/bin/sh
set -eu
cd "$(dirname "$0")"
sh -n install.sh
sh -n capybara.init

# 用替身函数验证 procd 注册的参数.
procd_open_instance() { echo open; }
procd_set_param() { echo "$*"; }
procd_close_instance() { echo close; }
. ./capybara.init
test "$USE_PROCD" = 1
test "$START" = 95
test "$STOP" = 10
# 仅模拟系统关机, 校验先记录再停止, 以及记录出错时的停止动作.
test_shutdown() {
    status=$1
    mock_program() { echo "$*"; return "$status"; }
    logger() { echo log; }
    stop() { echo stop; }
    eval "$(sed 's|/usr/bin/capybara record-shutdown|mock_program record-shutdown|' ./capybara.init)"
    shutdown
}
test "$(test_shutdown 0)" = 'record-shutdown
stop'
test "$(test_shutdown 1)" = 'record-shutdown
log
stop'
test "$(start_service)" = 'open
command /usr/bin/capybara
user root
group root
respawn 3600 5 5
term_timeout 190
stdout 1
stderr 1
close'

# 在临时目录模拟 SSH 和 OpenWrt 文件系统.
python3 - <<'PY'
import os
import subprocess
import tempfile
from pathlib import Path

with tempfile.TemporaryDirectory(dir=".") as tmp:
    root = Path(tmp).resolve()
    config = root / "Library/Application Support/Capybara/OpenWrt"
    config.mkdir(parents=True)
    for name in ("id_ed25519", "known_hosts"):
        (config / name).write_text("fixture")
    binary = root / "app"
    binary.write_bytes(b"test\x00\xff\n")
    ssh = root / "ssh"
    ssh.write_text("""#!/bin/sh
printf '%s\\0' "$@" > "$HOME/args"
cat > "$HOME/stdin"
""")
    ssh.chmod(0o755)
    env = dict(os.environ, HOME=str(root), PATH=f"{root}:{os.environ['PATH']}")

    # 用脚本记录 Make 命令, 核对前后端构建收到的版本标签.
    recorder = root / "record-version"
    recorder.write_text('#!/bin/sh\necho "<${VITE_CAPYBARA_VERSION-missing}> $2"\n')
    recorder.chmod(0o755)
    for goals, version in [(["build"], "1.2.3"), (["deploy-dev"], ""), (["build", "deploy-dev"], "")]:
        result = subprocess.run(["make", "-s", f"SHELL={recorder}", "VITE_CAPYBARA_VERSION=1.2.3", *goals],
                                cwd="..", env=env, capture_output=True, text=True, check=True)
        for command in ("npm --prefix web run build", "go build"):
            assert any(line.startswith(f"<{version}> ") and command in line for line in result.stdout.splitlines())

    install = ["sh", "install.sh", str(binary)]
    assert subprocess.run(install + ["other"], env=env, capture_output=True).returncode
    subprocess.run(install, env=env, check=True)
    args = (root / "args").read_text().rstrip("\0").split("\0")
    assert args[-2] == "root@127.0.0.1" and args[args.index("-p")+1] == "2222"
    assert args[args.index("-i")+1] == str(config / "id_ed25519")
    assert {"StrictHostKeyChecking=yes", "IdentitiesOnly=yes", "BatchMode=yes",
            f'UserKnownHostsFile="{config}/known_hosts"'} <= set(args)
    assert (root / "stdin").read_bytes() == binary.read_bytes()

    # 只执行改写到测试目录的远端脚本. 模拟传输中断, 成功重启和启动失败.
    for directory in ("usr/bin", "etc/init.d"):
        (root / directory).mkdir(parents=True)
    program = root / "usr/bin/capybara"
    program.write_bytes(b"old")
    service = root / "etc/init.d/capybara"
    header, marker, remote = args[-1].partition("\nCAPYBARA_INIT\n")
    assert marker
    remote = remote.replace("/usr/bin/", "./usr/bin/").replace("/etc/init.d/", "./etc/init.d/")
    remote = remote.replace("sleep 2", ":").replace("\n./etc/init.d/capybara ", "\nmock_service ")
    remote = remote.replace("if ! ./etc/init.d/capybara ", "if ! mock_service ")
    mock = 'mock_service() { echo "$1" >> log; test "$1" != "$fail"; }\n'
    cmd = ["sh", "-c", mock + header + marker + remote]
    def run(data, fail=""):
        return subprocess.run(cmd, input=data, cwd=root, env=dict(env, fail=fail),
                              capture_output=True).returncode
    assert run(b"short") and program.read_bytes() == b"old"
    assert run(binary.read_bytes()) == 0
    assert program.read_bytes() == binary.read_bytes()
    assert service.read_bytes() == Path("capybara.init").read_bytes()
    assert (root / "log").read_text().splitlines() == ["enable", "start", "running"]
    assert run(binary.read_bytes()) == 0
    assert (root / "log").read_text().splitlines()[-3:] == ["enable", "restart", "running"]
    assert run(binary.read_bytes(), "running")
PY
echo '部署脚本测试通过.'
