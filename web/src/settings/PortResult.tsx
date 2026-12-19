// 跨端口时保留旧页, 让通过代理或端口映射的用户自行选择入口.
export function PortResult({ port, uncertain }: { port: number; uncertain?: boolean }) {
  const address = new URL("/#settings", location.origin);
  address.port = String(port);
  return (
    <div className="flex flex-col gap-3 text-sm">
      <p>{uncertain ? "连接中断, 请检查原地址和新地址." : "运行端口已切换, 直连用户请打开新地址."}</p>
      <a className="text-accent underline wrap-anywhere" href={address.href} target="_blank" rel="noreferrer">
        {address.href}
      </a>
      <p className="text-muted">通过代理或端口转发访问时, 请将目标端口改为 {port}, 再刷新原页面.</p>
    </div>
  );
}
