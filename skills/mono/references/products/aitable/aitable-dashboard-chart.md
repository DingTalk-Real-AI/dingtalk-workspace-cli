# dashboard & chart — 仪表盘与图表

## 按需处理

新建/重构分析仪表盘、选图/指标/布局不明、图表批建恢复决策或异常复验时，执行下方闭环；只有统计步骤可按需读取 [record-stats](aitable-record-stats.md) 或 [psql](aitable-psql.md)。简单修改语义明确且已有合法配置时直接使用，缺少 Dashboard 完整配置时才读取 `dashboard config-example`。
已有真实 ID 时直接读取对应详情，不重复探索分组导航。

## 图表与组件类型

以下是 MCP 仪表盘组件契约 `1.0.0` 的选型速查。列出可用于普通 Widget 写入的 52 种类型；实际可用范围、配置和字段要求以当前环境返回的契约和模板为准。

| 用途 | 中文名与 `chartType` |
| --- | --- |
| 条形图（横向） | 条形图 `BAR`、堆积条形图 `STACKED_BAR`、百分比堆积条形图 `PERCENT_STACKED_BAR`、对比条形图 `BUTTERFLY_BAR` |
| 柱状图（纵向） | 柱状图 `HISTOGRAM`、堆积柱状图 `STACKED_HISTOGRAM`、百分比堆积柱状图 `PERCENT_STACKED_HISTOGRAM` |
| 折线、面积与组合 | 折线图 `LINE`、堆积折线图 `STACKED_LINE`、面积图 `AREA`、堆积面积图 `STACKED_AREA`、百分比堆积面积图 `PERCENT_STACKED_AREA`、组合图 `COMPOSITION` |
| 占比、分布与关系 | 饼图 `PIE`、环形图 `DONUT`、玫瑰图 `ROSE`、雷达图 `RADAR`、散点图 `SCATTER`、气泡图 `BUBBLE`、矩形树图 `TREEMAP` |
| 流程、词频与地理 | 漏斗图 `FUNNEL`、桑基图 `SANKEY`、词云 `WORD_CLOUD`、地图 `PLOT_MAP` |
| 指标与排行 | 统计数字 `SUMMARY`、指标卡 `STATISTICS`、进度图 `PROGRESS`、NPS 图 `NPS`、排行榜 `LEADERBOARD` |
| 表格与视图组件 | 表格 `GRID_VIEW`、看板 `KANBAN_VIEW`、日历 `CALENDAR_VIEW`、甘特 `GANTT_VIEW`、画册 `GALLERY_VIEW`、透视表 `PIVOT` |
| 列表组件 | 标准列表 `STANDARD_LIST_VIEW`、卡片列表 `CARD_LIST_VIEW`、详情列表 `DETAIL_LIST_VIEW`、聚合列表 `AGGREGATE_LIST_VIEW`、折叠列表 `COLLAPSIBLE_LIST_VIEW` |
| 布局与筛选 | 组合布局 `COMPOSITE_LAYOUT`、标签页 `TABS`、过滤器 `SLICER` |
| 内容与交互 | 文本 `RICH_TEXT`、按钮 `BUTTON`、图片 `IMAGE`、内嵌网页 `EMBED_WEBPAGE`、滚动文字 `MARQUEE`、AI 分析图表 `AI_ANALYZE` |
| 计时与抽奖 | 时钟 `CLOCK`、倒计时 `COUNTDOWN`、抽奖 `LOTTERY` |

查询页 `QUERY_PAGE` 也在组件契约中，用专用页面接口。表格、看板等视图组件属于仪表盘或 App 页面；用户要求在数据表里创建视图时，走数据表视图入口。

### 区分堆积、百分比堆积和组合图

同样是「按地区看各产品收入」，先确定用户要**并列比较金额、堆积金额总量，还是看地区内的占比**。明确的方向、分组和度量都需要保留。

| 用户要求 | 应选类型 | 写前及读回核对 |
| --- | --- | --- |
| 横向并列比较产品收入 | 条形图 `BAR` | 地区为类别、产品为系列，同一地区各系列并列。 |
| 横向堆积产品收入 | 堆积条形图 `STACKED_BAR` | 地区为类别、产品为系列，各段保留金额，每个地区的各段总和等于地区收入。纵向柱图用 `STACKED_HISTOGRAM`，面积图用 `STACKED_AREA`。 |
| 横向百分比堆积，比较各地区内产品收入占比 | 百分比堆积条形图 `PERCENT_STACKED_BAR` | 每个地区分别以本地区收入总额为分母。对非负且总额大于零的类别，各段合计约 100%。纵向柱图用 `PERCENT_STACKED_HISTOGRAM`，面积图用 `PERCENT_STACKED_AREA`。百分号格式只改显示，不能实现归一化。 |
| 同一图里收入用柱、成本用线 | 组合图 `COMPOSITION` | 核对两个度量分别绑定柱和折线。单来源字段度量在各自的 `measure[].composition.chartType` 设为 `HISTOGRAM`、`LINE`，按需求指定 `yAxisPosition`。多来源按所选契约绑定每个系列。 |

组合图的 `compositionStack` 只有不堆积和标准堆积两种模式，组合图与百分比堆积图是独立的能力。选定类型后按[获取与使用配置](#获取与使用配置)读取对应模板。提交前核对 `chartType` 和系列是否符合原请求，读回时再核对实际保存的类型和系列。当前环境无法表达用户明确要求时，说明缺口，不换成近似类型直接写入。

## 分析仪表盘执行闭环

1. 明确分析目标、Base/Table、字段、筛选范围、单位和目标视口；tableId/fieldId/viewId 使用当前身份下的真实返回值。
2. 用同范围的服务端统计取得预期值：单表直接统计走 record-stats，JOIN/派生计算等复杂分析走 psql；不下载全表在本地或模型上下文重算。图表公式 `average`、统计 `statsType=AVG`、SQL `AVG(...)` 分别按各自接口使用。
3. 按下方规则取得完整配置，选择图表及尺寸，按已确认的根网格和用户设计填写独立的 `layout`，写入前检查纵向压缩对必需对齐的影响。
4. 先确定写入是否需要组件契约版本，再选单图或批建入口。含年度等日期区间筛选时按下方专项确认版本后写入。保存逐项 index、真实 chartId、状态和回执。
5. 对原 chartId 独立回读 config/layout，并核对统计与实际页面；数值或布局不符时更新原 chartId，默认最多两轮修正与复验。分别交付配置、数值、页面结论；没有证据的项目标为未验证。

## 获取与使用配置

已有符合当前 leaf Schema 的合法 config 且指标/布局语义明确时直接创建/更新，不重复读模板。构造新建或复杂配置时仅读所需类型，已取得的模板复用；需求增加类型时再补取。以下类型仅为示例，实际只请求任务所需类型：

```bash
dws aitable +chart-templates --chart-types SUMMARY,HISTOGRAM,PIE --format json
```

命令成功后读取 `data.templates.TYPE`；有说明时阅读 `data.documentation.common` 和所需 `data.documentation.byType.TYPE`，说明不作为 config 提交。`documentation` 是可选说明：命令成功且模板合法时，即使说明缺失或有说明诊断，也依据本页、模板和真实上下文继续语义明确的配置，不因缺说明停止，不伪造说明或为补说明重复拉取全量模板。必需的配置、字段聚合、筛选或网格信息无法确认时，停止受影响步骤并说明缺口。

- 新建：复制完整 `data.templates.TYPE` 配置，绑定真实 tableId/fieldId/viewId，修改数据源、指标模式、公式和 `config.name`；保留未修改的颜色、图例、标签、坐标轴及其他展示字段，不重建最小 config。
- 更新：先用 chart get 读取当前完整 config，编辑完整副本后提交；保留未修改字段及显式 `false/none/null/自定义值`，不以新建模板覆盖已有配置。只改 layout 也必须带完整 config；提交标准 JSON，layout 不放进 config。
- 用户说“只改 X、其余保持”时，先列出本轮允许变化的配置路径，再比较原 config 与待提交副本；仅改筛选不得顺带重命名或改颜色，仅改标题只能改变 `name`。有必要联动的字段须符合真实契约并向用户说明；无法独立表达的要求先说明能力限制，不创造字段。
- 提交前检查未授权的增删改，尤其是数据源、筛选、系列、图例、配色和嵌套对象；差异超出本轮要求时重建副本，不提交。提交后对原 chartId 独立读回，逐项核对目标变化和其余字段；读回漂移先查原因，不用旧副本覆盖其他会话的新配置。
- 卡片标题用 `config.name`，`config.title` 不是标题别名；创建可省略 name，更新省略时保留原名，不提交空白名称。
- 标题与组件正文/按钮文字是否独立以当前类型契约为准；例如只有 `name` 而没有独立按钮文案字段时，不能承诺改标题后按钮文字保持不变，也不能用未知字段假装实现。
- Dashboard 完整 config 缺少结构时才调用一次 `dashboard config-example`，不默认读取两种全量模板。
- 当前 CLI 支持时，用 `+chart-templates --chart-types <所需真实类型> --include-schema=true` 按需读取契约；`chart create/update` 或 `+charts-create` 提供 `--component-contract-version` 且 MCP 模板返回 `contracts.version`、对应类型 Schema 和 `validation.versionBinding=true` 时，使用真实版本显式绑定写入，启用字段/选项等服务端语义校验。该参数属于命令顶层，不写入 config。显式绑定失败不得去掉版本重放；成功回执的 `data.componentContractVersion` 须一致，缺失时保留真实 ID 只读核对，不重建。旧 CLI/旧 MCP 没有该能力时使用其已有入口，不能猜版本或发送不存在的参数。
- 选项筛选先从真实字段元数据取得选项 ID，按所属字段使用；不能把显示名称、其他字段的 ID 或猜测 ID 作为筛选值。字段/元数据不可读时说明缺口，不通过改全局范围或放宽条件掩盖错误。


## 颜色配置

- 普通图表和抽奖用 `colors` 选择色板，当前为 `COLOR_PALETTE_1..7`；1 跟随主题。各色板的颜色序列与视觉含义以模板 `documentation.common` 为准。精确配色使用 `colorValues="#E54C00&&#22B989"`，其优先级高于预设，切回预设时清空。
- “固定蓝色”等明确颜色要求使用当前契约支持的自定义 `colorValues`，不能用跟随主题的 `COLOR_PALETTE_1` 代替；用户未指定精确色值时可选明确色值并告知，不能承诺主题色恒为蓝色。只改配色保留系列、图例和数据范围。
- NPS 使用 `colorSetName`：默认跟随主题，专用色组为字符串 `"0".."9"`，三色依次对应贬损者、中立者、推荐者；自定义 `colorValues` 必须三色。不要混用普通图表色板。
- SUMMARY/STATISTICS 的条件颜色写 `conditionalStyles=[{"operator":"gte","value":100,"colors":{"colors":"#22B989"}}]`；静态 `colors` 保持字符串。PROGRESS 改用规则颜色键 `strokeColor`，80% 的阈值传 `80`；指标卡百分比按原始比例，例如 80% 为 `0.8`。
- `conditionalStyles` 按数组顺序取第一条命中规则，只使用该规则中的颜色；`eq` 不会自动优先。例：`gte 0` 红在前、`eq 80` 绿在后，80 显示红色；需要优先的例外规则放在前面。
- 停用 SUMMARY/STATISTICS 的条件文字颜色时，将 `rangeColorEnabled_colors` 设为 JSON 布尔 `false`；PROGRESS 的条件填充颜色使用 `rangeColorEnabled_strokeColor=false`。保留原 `conditionalStyles`，关闭后回退到对应的静态 `colors`/`strokeColor`，未配置静态颜色时使用主题默认。重新启用同一键设为 `true`；各颜色属性的开关互不影响。
- 比较符为 `lt/lte/gt/gte/eq/between`，between 使用闭区间 `[min,max]`；其他细节以公共说明为准。已有规则继续保留，不能把条件对象放入静态颜色字段。
- 仅在必需颜色信息仍不明确时，可用 `dws aitable chart widgets-example` 查询一次带注释原文并复用；说明缺失本身不触发额外读取。

## 指标选择

SUMMARY 展示单个聚合数字，HISTOGRAM 比较分类，PIE 展示分布占比。记录计数用 `measureType=record-count`；其中冗余 measure 不决定聚合方式。改为字段统计时，同时切换为 `measureType=field` 并设置真实字段及公式，不能只替换 sum。

单表字段统计常用公式为 `count/unique-count/sum/average/max/min`，数值聚合绑定支持该计算的真实字段。

下面仅示意单表字段均值的指标部分，不能当作完整 config 提交；平均值使用 `average`，不用 `avg`、`AVG` 或 sum：

```json
{"measureType":"field","measure":[{"value":"<真实数值fieldId>","externalValue":[{"type":"formula","value":"average"}]}]}
```

多表数据源按对应模板配置，不套用单表指标结构；已有合法公式与展示设置按用户意图保留。排序依据真实字段类型和业务顺序，不按标签字面猜测数值顺序。

- 透视表度量别名按用户指定名称或真实字段名生成；模板中的 `string`、示例 ID 等占位值须在提交前逐项替换，不把示例当业务名称。读回并检查最终表头，金额正确不能代替名称验收。
- 漏斗先确认业务阶段顺序及源值含义。源值已经是各阶段总量时明确使用 `sumValue=false`，不再累计；只有用户需要累计且源值符合该计算含义时才开启。阶段排序使用当前模板支持的配置，不能按金额或标签字面重排业务流程；核对每阶段数值及转化率。

### 百分比换列、同比主值和零基期

- **百分比单位与换列。** 先用字段元数据和已知样本确认来源存储的是比例还是百分数点。比例 `0.25` 可用 `numberFormat.format=percent` 显示为 `25%`；普通数值列的 `25` 若已表示 `25%`，直接套该格式会显示 `2500%`。已有百分比字段按真实字段格式识别其预处理语义，普通百分数点列优先使用已存在且经核实的归一化来源（`25 / 100 = 0.25`）。换列时重新核对单位，只改目标图表的来源及必要联动配置。当前契约无法表达所需换算、又没有可用来源时，说明缺口；不猜单位或配置键，不为换展示格式改动源数据。
- **总体同比与地区同比。** 用相同筛选和统计口径汇总当期和基期，总体同比用 `(当期合计 - 基期合计) / 基期合计`，各地区分别用本地区两期合计计算。两年收入是独立数值列时，用服务端 `psql` 验算总体和分组结果。现有 `STATISTICS` 原生同比适用于同一度量按日期比较，主值仍是当期值。用户要求同比主值时，确认组件能绑定实际同比结果；缺少可持续更新的绑定时，说明可交付范围，不把 SQL 回执、说明文案或静态数值当成动态同比。
- **零基期。** 基期有数据且为 `0` 时标明「基期为 0，无法计算同比」。基期缺失时标明「缺少基期数据」，查询时保留有效零与缺失的区别。基期大于 `0`、当期确认为 `0` 时，同比增长率为 `−100%`。原生附项只显示 `--` 时，按两期数据确认原因；无法在页面标明原因时，报告该项未完整交付。

验收先按原 chartId 回读字段、聚合、筛选和数字格式，再独立核对页面主值及每组结果。百分比样例中，`0.25` 比例列和 `25` 百分数点列应均显示 `25%`，换列前后也一致。同比样例中，总收入 `600 → 350` 的主值应约为 `−41.67%`，华东 `20%`、华北 `−10%`、西部 `−100%`，华南 `0 → 50` 明确标为零基期不可计算。仅配置保存成功或只在文案中写出同比，均未达到页面验收。

## 筛选范围与失败恢复

- 同一活动数据源的非空视图与非空组件筛选互斥，即使视图本身没有筛选条件也一样。用户选择组件筛选时，在完整 config 副本中明确清空 `view`（`null` 或 `""`）；选择视图时清空 `filter`（`[]`）。不能静默丢掉任一范围；业务要求“视图范围再加条件”时，先说明专用视图方案及其影响，再按授权执行。
- 多表逐项检查 `dataSource.sources[].viewId/filter`，清空视图用 `viewId:""`；PROGRESS 分别检查 `currentView/currentFilter`、`targetView/targetFilter`，只处理当前启用的数据源。历史冲突配置若仅改标题或布局，原样保留旧范围；修改数据源或启用休眠模式时解决冲突，不据旧值保存成功声称筛选生效。
- 组件筛选被拒绝时，只修正原 chartId 的组件参数，保留其他图、全局筛选和共享视图；不能改全局日期、扩大范围或改说明冒充修复。新旧 MCP 均遵守上述规则；旧服务不报错不能代替范围核验，结果未知时只读对账。
- 用包含应排除记录的样本，分别核对记录条数、聚合分类数和数值；配置读回一致不能代替数据验收。不能删除重复维度值来凑记录条数。

**年度日期筛选。** 用真实日期字段 ID。当前仪表盘支持 `DATE_BETWEEN` 时，用 `between` 对象和两个 `exact`、`precision:"day"` 端点，按统计时区传入首日和末日的零点。查询将右端点推进到末日的次日零点，再按左闭右开比较。组件 Schema 标注左闭右开。按当前 `day` 精度的查询行为，`right.timestamp` 填所选末日，传次年元旦会将当天也计入。以下是上海时区 2025 年全年统计的 `filter` 示例，包含 1 月 1 日和 12 月 31 日。

```json
[{"fieldId":"<真实日期fieldId>","symbol":"DATE_BETWEEN","link":"AND","version":1,"value":{"type":"between","left":{"type":"exact","timestamp":1735660800000,"precision":"day"},"right":{"type":"exact","timestamp":1767110400000,"precision":"day"}}}]
```

- 两个 `timestamp` 都用 JSON 毫秒整数。先用 `+chart-templates --chart-types <所需类型> --include-schema=true` 核对版本及 Schema；旧 CLI 不支持该快捷参数时，改用原子 `chart templates --include-schema=true` 查询，契约缺失时停止该写入。当前 CLI 和 MCP 支持显式版本时，单图用带版本的 `chart create/update`，多图用 `+charts-create --component-contract-version <实际版本>`。批建缺版本能力时，在写入前改选已支持显式版本的单图命令。旧环境无版本能力时只使用已核实能保留数字类型的入口。
- 先判断外层回执成功，再核对 `data.componentContractVersion` 和批建逐项核验状态。按原 chartId 独立读回字段、区间、边界整数和聚合，用同口径 `record group-stats` 结果核对页面。跨年验收应给当年首日、末日及相邻年边界各配不同的非零金额，核对首末日计入、相邻年排除。回执缺失、边界变成字符串或页面合计不一致时说明未通过，保留原图，不去掉版本重放或改全局筛选。

## 动态 TopN

- 先核对当前类型模板是否提供 `topN`。普通 SUM/COUNT 排名使用原数据源和原生配置：`enabled=true`、`type=top/bottom`、数字 `count=N`，按真实维度/系列选择 `rankBy` 及所需字段；其余字段以当前模板为准。最低三项使用 `bottom` 和 `count=3`，不能改为“金额小于某阈值”。
- Top5 改 Top3 时，读取完整原配置，只改 `topN.count` 及用户明确要求的排名设置，保留原 sheet、指标、筛选、配色和布局。不能新建静态辅助表或把一次统计结果固化为新数据源冒充动态排名；原生能力不可用时明确说明限制，不宣称已完成动态 TopN。
- 是否启用 `showOthers` 按用户要求和实际聚合能力决定；AVG 等特殊聚合先确认支持正确的剩余数据聚合，不能把各组均值求和或不加权平均。真实分类“其他”与系统汇总项需分别核对，能力未确认时不承诺该组合正确。
- 独立核对前/后 N 个分类、顺序、零值和并列边界，并检查源数据变化后仍重新计算；测试数据修改须在已授权的隔离样本中进行。仅创建成功、首次数字正确或空仪表盘都不能作为动态交付通过。

## 排序、筛选与统计粒度

- `GRID_VIEW` 使用 `viewSort/viewGroup` 中的真实 `fieldId` 和 `direction=asc/desc`，不以轴图的 `sortRule` 替代；分别核对分组顺序和组内排序。读回中的大小写规范化不代表排序语义发生变化。
- 横向 `BAR` 的排名同时核对排序依据、`sortRule` 和页面从上到下的顺序；降序排名的最大值应在顶部，点击明细须对应同一项，不通过反转源记录掩盖坐标轴问题。
- 数据范围按前述视图/组件筛选互斥规则配置；使用包含应被排除记录的样本验证最终范围，不能只看配置已保存。记录明细条数、按供应商等维度聚合后的行数、每组计数分别验收，不能把重复维度值当作重复记录删除。
- `PIE/ROSE` 的 `record-count` 不要求补充无关 `measure`；百分比是辅助展示，不是第二个度量。同一计数饼图应只有一套扇区，数量与占比使用相同筛选范围。
- 汇总完成率使用完成条数合计除以总条数合计，不直接平均各部门百分比；保留原业务“完成”条件，不为展示需要改成另一个字段口径。
- 用户明确指定列值条件时按该列执行；例如“是否进入续展期=是”不能替换为自行根据日期或天数推导的条件。口径与当前数据不符时先报告差异，不擅自扩大筛选范围。

## 布局与验收

坐标/尺寸是网格单位。普通模式在原始类型已核准时，JSON number `2` 对应 V2 的 48 列，其他已验证值对应 V1 的 12 列；string `"2"` 不等于 number `2`。仅已确认应用模式时使用 48 列上下文；子容器有独立坐标系，不从现有布局的最大 x 推断列数。

| 类型 | V1 默认 / 最小 w×h | V2 默认 / 最小 w×h |
|---|---|---|
| SUMMARY | 4×4 / 2×4 | 16×12 / 8×8 |
| STATISTICS（单同环比） | 4×4 / 2×1 | 16×12 / 8×4 |
| HISTOGRAM、PIE、BAR、LINE | 4×5 / 3×4 | 16×15 / 12×12 |

其他类型参考对应模板与已核实规格，不猜统一最小值。按标题、分类数量、图例和视口调整尺寸；默认宽度不是固定占比，最小尺寸不保证页面可读。允许大小卡混排和纵向叠放，保留用户设计，不默认 arrange。

前端默认纵向压缩可能使卡片上移，声明 y 或配置回读一致不能证明页面保留空白。写入前检查要求顶对齐的卡片上方是否有不同的阻挡；已知压缩会破坏对齐时先调整布局，不能只提示风险后照写。没有浏览器也要先避开可从布局确定的冲突，页面仍单独标为未验收。

例如左上窄 KPI 与两张等高分析图，可采用独立分栏、让两分析图从 `y=0` 开始；KPI 高度按内容选择，不为对齐强制通栏或与分析图等高。这是可选方案，不覆盖用户明确指定的分区、顺序或坐标；要求与压缩机制冲突时，写前说明限制并确认替代方案，不插入空白业务卡片占位。

`+dashboard-diagnose` 是只读诊断：`geometryVerified` 只证明根几何；设计差异用 `--expected-layout` 比较，类型尺寸仅覆盖返回的 `sizeCheckedChartIds`，未列出或未提供覆盖信息的组件不能判为尺寸通过。`sizeIssues` 仅作提示，不阻断写入、不自动拉伸或重排；空 issues 不证明整体合格。`pageReadableVerified=false` 表示页面未验收，不代表页面失败或通过。

页面验收须固定视口、等待数据加载，检查标题、数值、配色、图例、标签与实际位置。浏览器或权限不可用时报告页面未验收，不以诊断/preview 或退出码代替。异常先核对完整 config、真实数据、筛选、指标和加载状态，再与模板对照；保留显式自定义配色，不凭图形外观推断图表类型或故障原因。

`SUMMARY` 与 `STATISTICS` 的最小高度不同；双同环比 `STATISTICS` 还需按模板核对宽度。说明保持简短，主值、单位和长说明须在目标视口实际可见，不能把说明文字当主值放大，也不以增大卡片掩盖主值被挤成零宽的问题。

## 写入恢复

| 逐项结果 | 后续动作 |
|---|---|
| failed 且明确写前拒绝 | 仅修正失败项，不重发整批 |
| accepted | 对原 chartId 只读回查，不重建 |
| verified | 仅表示配置回读通过，继续数值和页面验收 |
| unknown、超时或缺可靠 ID | 保留回执及已知 ID，只读对账；查询未找到或数量不足不证明未提交，不能据此补建；禁止切换批建/串行路径重放 |

批量结果逐项判断，顶层 success 或受理数量不代表全部完成；另一项失败不能使已提交项被当作未提交。明确未提交的 avg 参数错误可按回执修正为 average；写入结果未知或复验预算耗尽时停止写入并保留证据。

## 要点

- `dashboard get` 返回的 `charts[].chartId` 可直接给 `chart get` 使用
- `dashboard share get` 可能返回 `404`（`retryable:true`）——从未分享、甚至刚开启分享后立即查都可能 404；`data` 为 `{}`。按可重试错误处理，不要误判为参数拼错。它有时也会返回 `success + data`（如关闭分享之后），行为不稳定，别用它当"是否已分享"的唯一判据。
- `chart share get` 稳定返回 `success + data`（含 `enabled` 等），可用于分享状态判断；从未分享时 `enabled=false`，不会 404。
- ⚠️ **`dashboard share update` 开启 ORG 分享后返回的 `shareType` 是 `"[1]"`（未映射回 `ORG`，服务端已知问题）**；`chart share update --share-type ORG` 则正确返回 `shareType="ORG"`。判断 dashboard 是否 ORG 分享时对 `"[1]"` 做兼容。
- `chart share update` / `dashboard share update` 的 `--enabled` 是字符串 flag：`--enabled false`（空格）和 `--enabled=false` 都能正确关闭分享。

## dashboard 子命令

| 命令 | 用途 | 必填参数 | 说明 |
|------|------|----------|------|
| `dashboard get` | 获取仪表盘详情（含 charts 列表） | `--base-id` `--dashboard-id` | — |
| `dashboard create` | 创建仪表盘 | `--base-id` + (`--config` 或 `--name`) | `--name` 简化版创建空看板；`--config` 传完整 JSON |
| `dashboard update` | 更新仪表盘 | `--base-id` `--dashboard-id` + (`--config` 或 `--name`) | `--name` 仅改名；`--config` 更新完整配置 |
| `dashboard arrange` | 自动重排仪表盘图表布局 | `--base-id` `--dashboard-id` | 仅用户明确接受按行重排时使用，改变位置与宽高 |
| `dashboard delete` | 删除仪表盘 | `--base-id` `--dashboard-id` `--yes` | — |
| `dashboard config-example` | 查看仪表盘配置模板 | 无 | 仅在完整 config 结构缺失时调用一次 |
| `dashboard share get` | 获取仪表盘分享配置 | `--base-id` `--dashboard-id` | 可能 404，见上方要点 |
| `dashboard share update` | 更新仪表盘分享配置 | `--base-id` `--dashboard-id` `--enabled` | `--enabled true` 开启，`--share-type` 用 `ORG`（ORG 回显 `shareType="[1]"`）；部分组织禁用了 `PUBLIC` 公开分享；若报 `Illegal argument`，改用 `ORG`（组织内分享）。`--enabled false` 关闭 |

## chart 子命令

| 命令 | 用途 | 必填参数 |
|------|------|----------|
| `chart get` | 获取图表详情 | `--base-id` `--dashboard-id` `--chart-id` |
| `chart create` | 创建图表 | `--base-id` `--dashboard-id` `--config` `--layout` |
| `chart update` | 更新图表配置 | `--base-id` `--dashboard-id` `--chart-id` `--config` |
| `chart delete` | 删除图表 | `--base-id` `--dashboard-id` `--chart-id` `--yes` |
| `+chart-templates` | 读取请求类型配置与同级说明 | `--chart-types` |
| `chart share get` | 获取图表分享配置 | `--base-id` `--dashboard-id` `--chart-id` |
| `chart share update` | 更新图表分享配置（`--enabled true/false`，开启配 `--share-type`，用 `ORG`；部分组织禁用了 `PUBLIC` 公开分享；报 `Illegal argument` 时改用 `ORG`） | `--base-id` `--dashboard-id` `--chart-id` `--enabled` |

> `chart create` 的 `--layout` 是**必填**；它和携带 layout 的 `chart update` 都会在写前自动调用 `get_dashboard` 并强制校验根布局。已确认应用模式时传只读上下文参数 `--is-app-mode=true`，使用 48 列；否则只有 `schemaVersionTypeVerified=true` 时才按原始类型判断，JSON number `2` 为 48 列，其他已验证值为 12 列。证据缺失、布局越界或使用非根容器 `parentId` 时停止且不调用 Chart 写工具；`parentId` 省略、为空或 `root-responsive-layout` 均属于根布局。`schemaVersion` 与 `isAppMode` 不能写入 Dashboard/Chart config。`chart update` 的 `--config` 也**必填**——即便只想改 layout，也要带完整 config，否则服务端拒绝。

## 配置获取流程

配置读取、完整副本编辑和缺说明兼容按上方「获取与使用配置」执行。

## 保留设计、批量和接续

- 已有明确布局、大小卡混排或纵向叠放时，按声明的 `layout` 创建；创建后不默认追加 `arrange`。等高铺满只属于明确选择的按行重排策略。
- 同一 Dashboard 的 1～20 张图表使用 `+charts-create --charts <JSON数组>` 集中编排。需要显式版本时，在命令顶层传 `--component-contract-version`，整个批次使用同一版本。只有未绑定版本的调用可以用 `--server-batch=false` 强制串行；默认写前确认能力后优先服务端批建。逐图独立读取完整配置及布局，摘要和受理数量不等于 verified。
- `+dashboard-diagnose` 的尺寸覆盖、设计比较与页面验收边界见上方「布局与验收」。
- 新协议部署后，`+dashboard-preview` 返回真实前后布局及 source 摘要；原子 `dashboard arrange --expected-layout-fingerprint <真实摘要>` 在源布局已变化时停止。摘要和提交前检查不等价于原子 CAS。
- 多步构建使用 `+build-plan --plan plan.json --checkpoint task.json`。版本 1 计划固定同一 Base，声明顺序/dependsOn、完整业务参数及逐步回读断言；模板和结构化 `$ref` 由程序展开并绑定真实 ID。单表大结构优先 bootstrap。
- 中断后先 `+build-plan-verify --plan plan.json --checkpoint task.json`；接续写入用 `+build-plan ... --resume`。检查点绑定计划摘要、实际账号组织及 Base，已完成步骤重新核验，不重做；未知创建无可靠 ID 时停止并对账，不能按旧值或名称自动重建。
- AI 状态新入口部署后，使用 `+field-wait-ai --base-id <B> --table-id <T> --tasks <本轮taskId/fieldId/recordIds数组>`。指定记录可按本轮行任务终态结束等待；现有兼容接口不提供写回版本，因此结果可读性仍为未确认，标准输出保持 pending。固定等待、运行数量为 0、旧单元格非空均不能证明本轮完成。

### 设计诊断、等待恢复和离线统计

- `+dashboard-diagnose` 可传 `--expected-layout` 完整根设计及 `--regions` 指定区域；设计差异、区域并集覆盖和几何分别判断，不证明页面可读。子容器不套用根坐标。
- `+field-wait-ai --checkpoint <私有任务文件>` 保存全部原任务和逐行证据；恢复携带相同 `--tasks`、`--checkpoint` 和 `--resume`，只读续查，不重触发 AI。`+build-plan` 的固定记录 AI 步骤也持久保留等待证据；本轮结果未核实可读时保持 pending，阻断后续写入。
- `+task-report --checkpoint <文件>` 离线汇总统计，支持 `--baseline` 及显式客户端模型指标。缺失指标保持未知；不同输入/身份/模型/环境、未核验结果或不完整统计不产生提速结论。
- 新 DWS 在 Chart 布局写前核验后传递明确的应用模式布尔值。旧请求省略时 MCP 兼容只检查 48 列绝对上界，不能把它当作具体 12/48 列网格已验证。

默认 `+charts-create` / `+chart-templates` 在写前通过只读能力发现优先选择服务端批建 / 按类型模板；未绑定版本且明确缺能力时使用旧串行 / 全量模板。发现失败先排查，不发送写入；可用 `--server-batch=false` / `--server-filter=false` 强制旧路径。写入开始后任何超时或未知结果都不切换路径重放。
