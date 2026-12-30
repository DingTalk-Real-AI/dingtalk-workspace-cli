# Context Wiki 查看、编辑与验收

使用本仓库构建的 `./dws`。以下命令均选择单个已授权空间：

```sh
./dws ec wiki ls --context-set <空间ID>
./dws ec wiki stat --context-set <空间ID> --view status
./dws ec tree --context-set <空间UUID>
./dws ec read --read-ref 'wiki://<空间UUID>/p/pid_xxxxxxxxxxxx' --max-bytes 65536
./dws ec read --context-set <空间ID> --page-id <页面ID> --view edit
./dws ec write --context-set <空间ID> --page-id <页面ID> --content @./page.md --dry-run
./dws ec wiki task status --context-set <空间ID> --page-id <页面ID> --task-id <编辑回执任务ID>
./dws ec wiki build-changes --context-set <空间ID> --task-id <编译或重建任务ID> --format json
./dws ec wiki revisions --context-set <空间ID> --page-id <页面ID> --format json
./dws ec wiki revision --context-set <空间ID> --page-id <页面ID> --version 1 --format json
./dws ec wiki diff --context-set <空间ID> --page-id <页面ID> --from 1 --to 2 --format json
```

`ec wiki ls` 与 `ec wiki stat` 通过 `meta.pagination` 返回当前授权窗口的分页结果；`ec tree` 底层调用 `list_wiki`，支持 `--path` 下钻、`--limit`（默认 50，上限 100）和服务端 `--cursor` 续页，返回可直接交给 `ec read --read-ref` 的 `wiki://` 引用，空间未建 Wiki 时返回 `status=unavailable`、`reason=WIKI_NOT_BUILT`。页面读取需检查 `truncated` 或 `nextReadRef`，不能将截断正文再作为完整正文提交。

编辑会替换完整 Markdown，支持内联、`@文件` 和 stdin。`ec read --view edit` 返回编辑接口的 `bodyMd` 和页面类型；展示正文可能附加或重排服务端生成的来源区块，编辑前应使用编辑视图读取原文。该视图不能与 `--task-id` 或正文截断参数混用。先预览，再按正常确认提示提交。首页和索引不可编辑。`pending` 表示受理或待审核；只有 `materialized=true`，或原任务达到 `SUCCEEDED` 且结果为 `APPLIED/NO_CHANGE`，才表示生效。有 taskId 时用同一页面的 `ec wiki task status --task-id <任务ID>` 查询。结果未知时保留原正文与 `--idempotency-key`。

## 真实端到端验收

1. 构建 `make build`。创建名称以 `DINGEC95-` 开头的全新隔离空间，同时启用 RAG 和 Wiki，例如 `ec mkdir --name 'DINGEC95-Wiki-E2E-<唯一标记>' --learning-method emb --learning-method wiki`。记录返回的真实 contextSetId，不使用既有业务空间。
2. 编写合成 Markdown，说明所有数据均为虚构，至少包含两个主题。通过 `ec put --context-set <新空间ID> --file ./fixture.md` 上传。用 `ec task status --operation-id <任务ID>` 查询文件操作至终态，再用 `ec source status --context-set <新空间ID> --wait` 检查学习及发布。
3. 使用实际返回的 ID 和准确空间名运行下列脚本，每次选择新的空输出目录，保留旧轮次证据。`--yes` 授权脚本在该隔离空间的一篇非首页/索引文章追加标记，并以相同操作键重放；不会修改访问权限或枚举个人空间。

```sh
python3 scripts/dev/context-wiki-e2e.py \
  --context-set <新空间ID> \
  --fixture-name 'DINGEC95-Wiki-E2E-<唯一标记>' \
  --output-dir ./artifacts/context-wiki-e2e \
  --yes
```

脚本覆盖非空列表、状态、逐条目录翻页、完整/截断正文、编辑生效后回读，以及同键重放的任务或修订身份。对正文的比较保留用户内容中的换行和缩进，将实际服务端标记的生成来源区块及其末尾分隔空行单独处理；同时核对展示页确实包含新标记。最多翻 100 页，编辑任务默认等待 300 秒；任一业务错误立即保留失败证据，不自动重试写入。`report.json` 分开记录通过、失败、阻塞与未执行；`review_required` 不算编辑已生效。

4. 检查报告和每条脱敏回执后，删除**本轮创建**的空间：`./dws ec rm --context-set <新空间ID>`。确认明确的 `deleted=true`；失败时保留空间与操作 ID，不能清理其他空间。上传中断时先核实原任务并中止原 uploadId，不能将初始化操作成功误认为文件字节已传输。

脚本自身的安全和判定回归：`python3 -m unittest discover -s scripts/dev -p test_context_wiki_e2e.py -v`。这些离线回归与真实业务验收分别统计。后端依赖错误、构建中或缺少可读页面应如实记录，不用 Mock、空列表或 dry-run 替代端到端通过。
