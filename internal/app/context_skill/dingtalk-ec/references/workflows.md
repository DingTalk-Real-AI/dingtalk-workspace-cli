# 企业知识接入与检索

用户希望根据团队已有资料回答问题时，先运行 `dws schema ec --summary` 选择检索指令，再通过该指令的 Help 核对参数。引用查到的资料作答。只查知识库名称、节点、成员时使用 Wiki。

按目标构建团队知识空间时，先运行 `dws ec spec ls --format json` 选择场景。团队知识空间构建流程见 `dws ec spec read --id create-team-space --format json`，依照其中的输入、确认和验收步骤操作。首次关联 Agent 本地记忆时，先运行 `dws ec memory link --check --format json`，再按回执完成关联。上传资料前，用对应子命令的 Help 核对参数和目标空间。
