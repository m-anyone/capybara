# 智能分流初始数据

本目录包含 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 在 [35c897fd08a7e79cdc5b75a8a7a8057baa52284f](https://github.com/MetaCubeX/meta-rules-dat/tree/35c897fd08a7e79cdc5b75a8a7a8057baa52284f/geo) 发布的两个 MRS 文件. 内容保持原样, 网络可用后由 Mihomo 按天获取更新. 构建脚本及上游数据来源见[源项目](https://github.com/MetaCubeX/meta-rules-dat/tree/master/.github/workflows), 许可见[上游 GPLv3](https://github.com/MetaCubeX/meta-rules-dat/blob/master/LICENSE)和[项目许可](../../../LICENSE).

| 文件 | 上游路径 | SHA-256 |
|---|---|---|
| domain-cn.mrs | geo/geosite/cn.mrs | 0b8c7c4d9773471991dd65737fdb16f3bf1baf2512c8b764d4c235318f01b7c6 |
| ip-cn.mrs | geo/geoip/cn.mrs | aa4ca144d92cb78fe57d5dec51a18968e09513cbd56e525cb994808ab272eab7 |

更新初始数据时从固定提交下载, 核对文件大小和摘要, 同步更新此表并用受支持的 Mihomo 验证两份规则.
