// 控制口仅监听回环. 空对象指向 -f 给定的当前配置文件. 口令只作为本机请求头发送.
function reloadCore(secret) {
    let loop = require("uloop"), status = 0;
    loop.init();
    let client;
    client = require("uclient").new("http://127.0.0.1:19091/configs", null, {
        header_done: function() { status = client.status().status; loop.end(); },
        error: function() { loop.end(); }
    });
    if (!client || !client.set_timeout(26000) || !client.connect() ||
        !client.request("PUT", {
            headers: {"Authorization": "Bearer " + secret, "Content-Type": "application/json"},
            post_data: "{}"
        })) return false;
    loop.run();
    client.disconnect();
    return status === 204;
}
