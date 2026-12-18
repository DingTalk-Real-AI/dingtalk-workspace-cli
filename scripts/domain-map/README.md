# 本地企业网关验证

在仓库根目录执行 `make build && python3 scripts/domain-map/verify.py`。需要项目 Go 工具链、Python 3 和 openssl。脚本自动生成临时证书，通过 DWS_CA_BUNDLE 追加信任，使用隔离配置目录和虚构 token。网关、模拟上游和 CONNECT 记录器均监听回环随机端口。

脚本输出 CLI 的 show、explain、模拟上游响应和网关逐请求 flush 的 JSON 访问日志。两条成功响应分别验证纯域名和前缀映射。STRICT 拦截时记录器无访问，关闭开关后记录器收到原域名的 CONNECT 并按设计返回 403。全部断言通过时输出 PASS。

随后脚本用 `go test -count=1` 运行下载测试，调用白板和钉盘的生产下载函数。HTTPS 网关向模拟上游转发 Range，并把 Content-Range 返回给客户端。日志应依次出现 `/files/board` 200、`/files/range` 206（`bytes=0-0` 探测）和 206（`bytes=1-3` 分片）。测试核对落盘内容、分片偏移和总长度。
