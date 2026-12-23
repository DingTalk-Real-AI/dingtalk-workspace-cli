# DWS Skill 内容框架合同

`skills/multi` 是产品与共享 Skill 的源目录。安装行为见
[DWS 预制 Skill 安装与升级 RFC](rfc-skill-installation-and-upgrade.md)。
正文边界、分页判据、写前确认和脚本清单见 [Skill 工程指南](skill-engineering-guide.md)。

## 1. 产品 Skill 目录

公共安装器可发现 `skills/multi/dingtalk-*/SKILL.md`。

新建 `skills/multi/<name>/` 时必须满足：

1. **命名**
   - 产品 skill：`dingtalk-<product>`（小写、连字符）
   - 共享 skill：仅允许 `dingtalk-shared`
2. **根文件**
   - 必有 `SKILL.md`（YAML frontmatter + 正文）
   - `references/` 可承载任务、参数、约束和示例
   - `scripts/` 可选；脚本须被本 skill 树内某 `.md` 引用，或在所属 Skill 的参考中说明适用范围
3. **Frontmatter 最小集**（产品 / shared）
   - `name`：与目录名一致
   - `description`：非空，含触发意图与边界
   - `metadata.category`：`product` 或 `shared`（允许历史写法把 `cli_version` 放在 frontmatter 顶层）
   - `metadata.requires.bins`：含 `dws`
4. **契约块**
   - 产品 skill 推荐内嵌 `<!-- DWS_RUNTIME_CONTRACT_START -->…END -->` **或** 明确 PREREQUISITE 指向 `dingtalk-shared`
   - `dingtalk-shared` 承载跨产品路由与全局协议落点

### 推荐骨架

```text
skills/multi/dingtalk-example/
├── SKILL.md
├── references/
│   ├── example.md          # 主产品面
│   └── …                   # 子章节 / 意图表
└── scripts/                # 可选；须被 md 引用
    └── example_helper.py
```

## 2. 共享内容（`dingtalk-shared`）

| 职责 | 落点 |
|---|---|
| 跨产品路由 / 工作流 | `references/routing.md`、`workflow-routing.md`、`intent-guide.md` |
| 运行时最小契约长文 | `references/runtime-contract.md`（受 context-budget 约束） |
| 全局协议（确认门禁 / Schema 教学等） | `references/` |
| 公共参考 | `error-codes`、`url-patterns`、`capability-limits`、`channel-login`、`global-reference`、`recipes/`（`conventions.md`、`meta.md`、`lite-catalog.md`） |

产品专属规则（如 AI 表格 `field-rules`）由对应的 `dingtalk-*` 维护。

## 3. 发布制品

| ZIP 路径 | 内容 |
|---|---|
| `multi/` | `skills/multi/` 的各产品和共享 Skill |
| `LICENSE`、`NOTICE` | 来自仓库根目录的许可证与版权声明 |

`dws skill setup --source <path>` 接受 ZIP 解压根目录、`multi/` 目录或源码仓库根目录。

## 4. 变更验收

编辑对应产品或共享 Skill 后，运行 `make skill-command-integrity` 核对 CLI 引用，运行
`make policy` 检查上下文预算和文档链路。
