package cli

import "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli/schemaruntime"

// SchemaView is an in-memory, read-only projection of one resolved live build.
// It does not consult host caches, regenerate artifacts or rebuild Cobra trees.
type SchemaView struct {
	registry SchemaRegistry
	index    SchemaIndex
}

func NewSchemaView(resolved ResolvedSchemaBuild) (*SchemaView, error) {
	index, err := resolved.registry.Index()
	if err != nil {
		return nil, err
	}
	return &SchemaView{registry: resolved.registry, index: index}, nil
}
func (v *SchemaView) Query(path string) (map[string]any, error) {
	if path == "" {
		return schemaruntime.RenderOverview(v.registry, schemaruntime.TrustedHashes{})
	}
	return schemaruntime.RenderQuery(v.registry, v.index, path)
}
