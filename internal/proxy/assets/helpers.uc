// 由 procd 及网络事件独立调用. 运行时配置仅写入内存文件系统, 源地址变动不写闪存.
function query(cmd) {
    let p = fs.popen(cmd, "r");
    if (!p) exit(1);
    let result = p.read("all") || "";
    return p.close() === 0 ? result : null;
}
function save(path, data) {
    let tmp = path + ".new";
    let n = fs.writefile(tmp,data);
    if (n !== length(data) || !fs.rename(tmp,path)) exit(1);
}
