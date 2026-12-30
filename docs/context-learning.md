# 查看 Context 学习进度

以下命令只读，空间、来源、条目和学习代次均使用先前成功响应中的真实值。空间 ID 同时作为请求范围；服务端仍校验当前身份的访问权限。

```sh
# 已有来源及其真实构建状态，保留配置版本与学习版本的区别。
dws ec source status --context-set <空间ID>

# 空间运行态的一页，保留原生来源窗口及算法/Wiki状态。
dws ec stat --context-set <空间ID> --view runtime --page-size 20

# 默认查看单来源学习进度。
dws ec item status --context-set <空间ID> --source-id <来源ID>

# 显式查看空间汇总及逐来源进度。
dws ec item status --context-set <空间ID> --scope space

# 已启用图谱的 Dataset 空间可查看空间级图谱学习状态（不代表单文件可查）；单层空间同理按实际启用的学习方式（wiki / emb / graph）筛选。
dws ec item status --context-set <空间ID> --scope space --algorithm-id graph

# 按来源状态返回的学习代次列条目，可按处理状态与名称筛选。
dws ec item ls --context-set <空间ID> --source-id <来源ID> --expected-learning-generation <学习代次> --item-pipeline FAILED --name <名称>

# 使用同一来源列表返回的条目 ID 读取详情。
dws ec item stat --context-set <空间ID> --source-id <来源ID> --item-id <条目ID>

# 查询单条或跨批次多条知识的 RAG(emb)/Wiki(wiki)/知识图谱(graph) 分路学习进度及可查状态。
dws ec item availability --context-set <空间ID> --item-ids <文件ID1> --item-ids <文件ID2> --format json

# 按上传批次 taskId 批量查询该批文件的分路可用状态与 summary 汇总，可叠加 --item-ids 取交集或 --algorithm-id 筛选单条链路。
dws ec item availability --context-set <空间ID> --task-id <批次ID> --limit 20 --format json
dws ec item availability --context-set <空间ID> --task-id <批次ID> --item-ids <文件ID1> --algorithm-id graph --format json

# 查询托管原文当前有效版本（替换同名文件前先核对 fileId 与 currentVersion）。
dws ec file version --context-set <空间ID> --file-id <文件ID> --format json

# 按唯一 fileId 与乐观锁预期版本安全替换托管原文（支持 --file 或 --content，重复提交保持同一 --idempotency-key）。
dws ec file replace --context-set <空间ID> --file-id <文件ID> --expected-version <当前版本> --file <本地文件路径> --dry-run

# 提交超时或遇处理中（CHAT-B100-01-01-013）时优先查询原替换操作回执，再按 ec item availability 核对三路生效版本。
dws ec file replace-status --context-set <空间ID> --file-id <文件ID> --operation-id <替换操作ID> --format json
```

`ec item availability` 要求 Dataset 空间 UUID，且 `--item-ids`（1 至 100 个去重 UUID，保留顺序）与 `--task-id` 至少提供一项；同时提供时返回交集。省略 `--algorithm-id` 时返回全部三条链路（`emb`、`wiki`、`graph`）的 `stage`、`progress`、`availability`、`servingSourceVersion`、`artifactVersion`、`reason`、`retryAction` 及全选集 `summary` 汇总。翻页时保持原查询条件不变并将 `meta.pagination.next_token` 原样传入 `--cursor`。当 `availability` 为 `UNKNOWN` 或 `NOT_READY`（如 `VERSION_UNCONFIRMED`、`VERSION_UNBOUND`）且 `retryAction=RECHECK` 时，表示尚待复查而非可查或需重新上传。

runtime 和条目列表每次读取一页。续页使用 `meta.pagination.next_token` 原样传入 `--cursor`；即使本页为空，只要 `endpoint_exhausted=false` 就还有后页。页大小范围为 1 至 100，默认 20。游标不能跨身份、空间、来源、筛选、学习代次或页大小复用。

runtime 的 `runtimeScope=SOURCE_PAGE` 表示当前来源窗口。原 HSF 的顶层 `sources` 为空时，应使用来源状态接口查看来源明细；空间学习条目汇总使用 `ec item status --scope space`。

`ec item status` 默认要求 `--source-id`。空间汇总不能同时传来源或学习代次。按来源列条目必须提供 `--expected-learning-generation`；代次可以是 0，代次变化时重新读取来源状态并从第一页开始。状态筛选支持 `ACTIVE/COMPLETED/FAILED/UNSUPPORTED/IGNORED/ALL`，其中 `ALL` 不包含忽略项。

未知计数保留 `null`；来源挂载或学习任务受理不等于构建、编译或发布完成。条目详情保留失败信息与可执行动作，但不会自动重试条目。`--dry-run` 只展示拟调用工具及参数，不访问远端，也不证明业务调用成功。

`ec stat` 默认保留 `metadata` 视图以读取配置代次及刷新策略；学习运行态必须显式指定 `--view runtime`。`--cursor` 和 `--page-size` 仅支持 runtime 视图。

`source status --wait --source-id <来源ID>` 只等待指定来源的完整学习、编译和发布回执；算法完成态兼容 `READY` 与 `SUCCEEDED`。即使空间汇总仍在更新，已满足全部阶段及产物计数的指定来源也可结束等待。不指定 `--source-id` 时仍等待空间汇总就绪；缺阶段、计数未知或发布未完成不会提前结束。
