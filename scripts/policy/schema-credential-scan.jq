# 只在扫描副本中替换已声明的别名元素，保留其余别名、描述和来源信息。
def scan_reset_alias:
  if type == "object" and .canonical_path == "dev.reset_dev_app_credentials" and (.parameters | type) == "object" then
    .parameters["old-secret"] as $parameter |
    if ($parameter | type) == "object"
       and $parameter.type == "string"
       and $parameter.property == "oldClientSecret"
       and $parameter.required == true
       and ($parameter.description | type) == "string"
       and ($parameter.aliases | type) == "array"
       and all($parameter.aliases[]; type == "string")
       and ($parameter | keys - ["aliases", "description", "field_provenance", "property", "required", "type"] | length) == 0
       and (($parameter | has("field_provenance") | not) or
            (($parameter.field_provenance | type) == "object" and
             ($parameter.field_provenance | keys - ["description", "property", "required", "required_when", "type"] | length) == 0))
    then .parameters["old-secret"].aliases |= map(if . == "old-client-secret" then "old-credential-parameter" else . end)
    else . end
  else . end;

# 仅处理 Catalog 的工具声明或独立工具，避免把示例中嵌套的同形对象当作声明。
if type == "object" and (.tools | type) == "object" and (.tools | has("dev.reset_dev_app_credentials"))
then .tools["dev.reset_dev_app_credentials"] |= scan_reset_alias
else scan_reset_alias end |

# 仅允许 dev.connect 的已声明 argv 参数名，默认值与未知元数据不豁免。
walk(
  if type == "object" and .canonical_path == "dev.connect" and (.parameters | type) == "object" then
    .parameters["robot-client-secret"] as $parameter |
    if (.parameters | has("robot-credential-parameter") | not)
       and ($parameter | type) == "object"
       and $parameter.type == "string"
       and $parameter.property == "robotClientSecret"
       and ($parameter.required | type) == "boolean"
       and ($parameter | keys - ["description", "field_provenance", "property", "required", "type"] | length) == 0
       and (($parameter.field_provenance // {}) | keys - ["description", "property", "required", "required_when", "type"] | length) == 0
    then .parameters |= with_entries(if .key == "robot-client-secret" then .key = "robot-credential-parameter" else . end)
    else . end
  else . end
)
