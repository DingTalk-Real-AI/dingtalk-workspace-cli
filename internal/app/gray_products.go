package app

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cli"
	bundled "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/skills"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const grayProductsConfig = "gray-products.json"

//go:embed gray-products.json all:context_skill
var grayProductResources embed.FS

type grayProduct struct {
	id    string
	skill *graySkill
}

var packagedGrayProducts = sync.OnceValues(func() ([]grayProduct, error) {
	return loadGrayProducts(grayProductResources, bundled.FS)
})

// Decode an object without silently overriding duplicate keys.
func grayConfigObject(data []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("无效的 JSON: %w", err)
	}
	if token != json.Delim('{') {
		return nil, fmt.Errorf("必须是 JSON 对象")
	}
	result := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("无效的 JSON: %w", err)
		}
		key := token.(string) // Decoder 只在对象键位置返回字符串。
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("重复键 %q", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, fmt.Errorf("无效的 JSON: %w", err)
		}
		result[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, fmt.Errorf("无效的 JSON: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("无效的 JSON: 对象后存在额外内容")
	}
	return result, nil
}

func loadGrayProducts(resources, publicSkills fs.FS) ([]grayProduct, error) {
	data, err := fs.ReadFile(resources, grayProductsConfig)
	if err != nil {
		return nil, err
	}
	top, err := grayConfigObject(data)
	if err != nil {
		return nil, err
	}
	if len(top) != 1 || top["products"] == nil {
		return nil, fmt.Errorf("清单必须包含且仅包含 products")
	}
	products, err := grayConfigObject(top["products"])
	if err != nil {
		return nil, fmt.Errorf("products: %w", err)
	}
	if len(products) == 0 {
		return nil, nil
	}
	seenSkills := make(map[string]string)
	publicEntries, err := fs.ReadDir(publicSkills, "multi")
	if err != nil {
		return nil, fmt.Errorf("读取正式 multi Skill: %w", err)
	}
	for _, entry := range publicEntries {
		if entry.IsDir() {
			seenSkills[strings.ToLower(entry.Name())] = "正式 multi Skill " + entry.Name()
		}
	}
	result := make([]grayProduct, 0, len(products))
	for _, id := range slices.Sorted(maps.Keys(products)) {
		if id == "" || strings.TrimSpace(id) != id {
			return nil, fmt.Errorf("无效的产品 ID %q", id)
		}
		entry, err := grayConfigObject(products[id])
		if err != nil {
			return nil, fmt.Errorf("products.%s: %w", id, err)
		}
		product := grayProduct{id: id}
		if len(entry) > 0 {
			if len(entry) != 1 || entry["skill"] == nil {
				return nil, fmt.Errorf("products.%s 只接受 skill 字段", id)
			}
			var dir string
			if err := json.Unmarshal(entry["skill"], &dir); err != nil {
				return nil, fmt.Errorf("products.%s.skill: %w", id, err)
			}
			skill, err := loadProductGraySkill(resources, id, dir)
			if err != nil {
				return nil, fmt.Errorf("products.%s.skill: %w", id, err)
			}
			key := strings.ToLower(skill.Name)
			if owner, exists := seenSkills[key]; exists {
				return nil, fmt.Errorf("%s 和产品 %q 使用了相同的 Skill 安装名 %q", owner, id, skill.Name)
			}
			seenSkills[key] = fmt.Sprintf("产品 %q", id)
			product.skill = &skill
		}
		result = append(result, product)
	}
	return result, nil
}

func loadProductGraySkill(resources fs.FS, id, dir string) (graySkill, error) {
	if !strings.HasPrefix(dir, "context_skill/") || !fs.ValidPath(dir) ||
		strings.ContainsAny(dir, "\\:") || strings.TrimSpace(dir) != dir {
		return graySkill{}, fmt.Errorf("无效的 Skill 包路径 %q", dir)
	}
	files, err := fs.Sub(resources, dir)
	if err != nil {
		return graySkill{}, err
	}
	body, err := fs.ReadFile(files, "SKILL.md")
	if err != nil {
		return graySkill{}, err
	}
	normalized := strings.ReplaceAll(string(body), "\r\n", "\n")
	rest, began := strings.CutPrefix(normalized, "---\n")
	header, content, ended := strings.Cut(rest, "\n---\n")
	if !began || !ended || strings.TrimSpace(content) == "" {
		return graySkill{}, fmt.Errorf("SKILL.md 需要完整的 YAML frontmatter 和正文")
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(header), &meta); err != nil {
		return graySkill{}, fmt.Errorf("无效的 SKILL.md frontmatter: %w", err)
	}
	if strings.TrimSpace(meta.Description) == "" {
		return graySkill{}, fmt.Errorf("SKILL.md frontmatter 缺少 description")
	}
	if meta.Name != path.Base(dir) {
		return graySkill{}, fmt.Errorf("Skill name %q 与目录名 %q 不一致", meta.Name, path.Base(dir))
	}
	return graySkill{Product: id, Name: meta.Name, Files: files}, nil
}

func mountGrayProducts(root *cobra.Command, products []grayProduct, partial bool) ([]graySkill, error) {
	if len(products) == 0 {
		return nil, nil
	}
	builtins := make(map[string]*cobra.Command)
	for _, command := range root.Commands() {
		builtins[command.Name()] = command
	}
	var skills []graySkill
	for _, product := range products {
		command := builtins[product.id]
		if command == nil {
			if partial {
				continue
			}
			return nil, fmt.Errorf("找不到内置顶层命令 %q", product.id)
		}
		if command.Annotations == nil {
			command.Annotations = make(map[string]string)
		}
		command.Annotations[cli.GrayProduct] = product.id
		command.Annotations[cli.GrayCachedProduct] = product.id
		if product.skill != nil {
			skills = append(skills, *product.skill)
		}
	}
	return skills, nil
}
