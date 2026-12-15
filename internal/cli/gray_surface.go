package cli

import (
	"fmt"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cmdpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	"github.com/spf13/cobra"
)

// GraySurface is derived from one assembled command tree. The Schema cache
// stays account-independent. Filtering happens only when rendering a query.
type GraySurface struct {
	access GrayAccess
	paths  map[string]grayRule
	nodes  map[*cobra.Command]grayRule
	leaves map[string]map[string]grayRule
}

// ProtectArgumentDiscovery runs only at the process boundary, while the
// arguments for completion and spelling suggestions are still available.
func (s *GraySurface) ProtectArgumentDiscovery(root *cobra.Command, args []string) {
	if len(s.nodes) == 0 || len(args) == 0 {
		return
	}
	complete := args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd
	if !complete {
		target, rest, err := root.Find(args)
		if err == nil && (len(rest) == 0 || target.Runnable() && !target.HasSubCommands()) {
			return
		}
	}
	g := s.cached(root)
	for c, r := range s.nodes {
		if c.Root() == root && !r.allows(g) {
			c.Hidden = true
		}
	}
	if complete && len(args) > 1 {
		// Cobra lists flags on an exact completion target even when that
		// target is hidden. Suppress its reply without removing the command.
		target, _, err := root.Find(args[1 : len(args)-1])
		if err == nil && target != nil && !ruleFor(target).allows(g) {
			previous := root.PersistentPreRunE
			root.PersistentPreRunE = func(cmd *cobra.Command, runArgs []string) error {
				if cmd.Name() != cobra.ShellCompRequestCmd {
					if previous != nil {
						return previous(cmd, runArgs)
					}
					return nil
				}
				cmd.RunE = func(cmd *cobra.Command, _ []string) error {
					_, err := fmt.Fprintf(cmd.OutOrStdout(), ":%d\n", cobra.ShellCompDirectiveNoFileComp)
					return err
				}
				return nil
			}
		}
	}
}

func (s *GraySurface) Bind(root *cobra.Command, access GrayAccess) {
	s.access = access
	s.paths = make(map[string]grayRule)
	s.nodes = make(map[*cobra.Command]grayRule)
	s.leaves = make(map[string]map[string]grayRule)
	var visit func(*cobra.Command)
	visit = func(c *cobra.Command) {
		r := ruleFor(c)
		if r != (grayRule{}) {
			path := strings.TrimPrefix(c.CommandPath(), root.Name()+" ")
			s.nodes[c] = r
			s.paths[path] = r
			if final, ok := contractfinal.RuntimeContractFinal(c); ok && final.Identity != nil {
				id := final.Identity
				s.paths[id.CanonicalPath] = r
				for _, alias := range id.Aliases {
					s.paths[alias] = r
				}
				product := strings.Fields(path)[0]
				if s.leaves[product] == nil {
					s.leaves[product] = make(map[string]grayRule)
				}
				s.leaves[product][id.CanonicalPath] = r
			}
		}
		for _, child := range c.Commands() {
			visit(child)
		}
	}
	visit(root)
	for alias, r := range s.paths {
		target, rest, err := root.Find(strings.Fields(alias))
		if err != nil || len(rest) != 0 || target == root || ruleFor(target) != (grayRule{}) {
			continue
		}
		// Some historical aliases are distinct Cobra leaves.
		if target.Annotations == nil {
			target.Annotations = map[string]string{}
		}
		target.Annotations[GrayProduct] = r.product
		target.Annotations[GrayCommand] = r.command
		if r.cachedProduct {
			target.Annotations[GrayCachedProduct] = r.product
		}
		s.nodes[target] = r
	}
}

func (s *GraySurface) rule(path string) grayRule {
	if r, found := s.paths[strings.TrimSpace(path)]; found {
		return r
	}
	normalized := normalizeSchemaQueryCLIPath(path)
	if r, found := s.paths[normalized]; found {
		return r
	}
	product, _, _ := strings.Cut(normalized, " ")
	return s.paths[product]
}

func (s *GraySurface) cached(cmd *cobra.Command) GrayGrants {
	if s.access == nil || len(s.nodes) == 0 {
		return GrayGrants{}
	}
	g, _ := s.access(cmd, GrayCached)
	return g
}

// WithPresentation temporarily hides inaccessible nodes without changing
// the tree used to build shared Schema delivery artifacts.
func (s *GraySurface) WithPresentation(cmd *cobra.Command, render func()) {
	if len(s.nodes) == 0 {
		render()
		return
	}
	relevant := false
	for c := cmd; c != nil; c = c.Parent() {
		if _, ok := s.nodes[c]; ok {
			relevant = true
			break
		}
	}
	if !relevant {
		for c := range s.nodes {
			if c.Parent() == cmd {
				relevant = true
				break
			}
		}
	}
	if !relevant {
		render()
		return
	}
	g := s.cached(cmd)
	if !ruleFor(cmd).allows(g) {
		fmt.Fprintln(cmd.OutOrStdout(), "当前账号无可见指令")
		return
	}
	var changed []*cobra.Command
	for c, r := range s.nodes {
		if !r.allows(g) && !c.Hidden {
			changed = append(changed, c)
			c.Hidden = true
		}
	}
	defer func() {
		for _, c := range changed {
			c.Hidden = false
		}
	}()
	render()
}

func grayRows(v any) []map[string]any {
	switch rows := v.(type) {
	case []map[string]any:
		return rows
	case []any:
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if m, ok := row.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func (s *GraySurface) filterTools(row map[string]any, g GrayGrants) int {
	tools := grayRows(row["tools"])
	visible := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		id, _ := t["canonical_path"].(string)
		if s.rule(id).allows(g) {
			visible = append(visible, t)
		}
	}
	row["tools"] = visible
	return len(visible)
}

func (s *GraySurface) filter(payload map[string]any, g GrayGrants) error {
	return s.filterWithPolicy(payload, g, nil)
}

func (s *GraySurface) filterWithPolicy(payload map[string]any, g GrayGrants, policy *cmdpolicy.Snapshot) error {
	if id, ok := payload["canonical_path"].(string); ok && !s.rule(id).allows(g) {
		return fmt.Errorf("当前账号无可见指令")
	}
	if raw, ok := payload["products"]; ok {
		visible := []map[string]any{}
		total := 0
		for _, p := range grayRows(raw) {
			id, _ := p["id"].(string)
			if !s.rule(id).allows(g) {
				continue
			}
			count := 0
			if _, ok := p["tools"]; ok {
				count = s.filterTools(p, g)
			} else {
				fmt.Sscan(fmt.Sprint(p["tool_count"]), &count)
				for canonicalPath, r := range s.leaves[id] {
					if policy.State() == cmdpolicy.StateActive {
						if decision, found := policy.Lookup(canonicalPath); !found || !decision.Allowed {
							continue
						}
					}
					if !r.allows(g) {
						count--
					}
				}
			}
			if count < 0 {
				count = 0
			}
			p["tool_count"] = count
			total += count
			visible = append(visible, p)
		}
		payload["products"] = visible
		payload["tool_count"] = total
		if _, ok := payload["count"]; ok {
			payload["count"] = len(visible)
		}
	} else if p, ok := payload["product"].(map[string]any); ok {
		n := s.filterTools(p, g)
		p["tool_count"] = n
		payload["count"] = n
	} else if _, ok := payload["tools"]; ok {
		payload["count"] = s.filterTools(payload, g)
	}
	return nil
}
