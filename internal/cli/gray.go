package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/cmdpolicy"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/corecmd/contractfinal"
	apperrors "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/errors"
	"github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/output"
	"github.com/spf13/cobra"
)

const GrayProduct = "dws.gray.product"
const GrayCommand = "dws.gray.command"

// GrayCachedProduct opts a product into cached discovery and execution with a
// refresh when the account has no current decision.
const GrayCachedProduct = "dws.gray.cached-product"

type GrayGrants struct {
	Products []string `json:"grayProducts"`
	Commands []string `json:"grayCommands"`
	TTL      int      `json:"ttlSeconds"`
}

type GrayMode int

const (
	GrayCached GrayMode = iota
	GrayDiscover
	GrayExecute
)

// GrayAccess obtains the account-specific decision for the current invocation.
type GrayAccess func(*cobra.Command, GrayMode) (GrayGrants, error)

type grayRule struct {
	product, command string
	cachedProduct    bool
}

func ruleFor(cmd *cobra.Command) grayRule {
	var r grayRule
	for c := cmd; c != nil; c = c.Parent() {
		if v := c.Annotations[GrayProduct]; v != "" {
			r.product = v
			r.cachedProduct = c.Annotations[GrayCachedProduct] == v
		}
		if v := c.Annotations[GrayCommand]; v != "" {
			r.command = v
		}
	}
	return r
}
func includesGray(ids []string, id string) bool {
	if id == "" {
		return true
	}
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
func (r grayRule) allows(g GrayGrants) bool {
	return includesGray(g.Products, r.product) && includesGray(g.Commands, r.command)
}

func CheckGrayExecution(cmd *cobra.Command, access GrayAccess) error {
	r := ruleFor(cmd)
	if r == (grayRule{}) {
		return nil
	}
	mode := GrayExecute
	if r.cachedProduct {
		mode = GrayDiscover
		dryRun, _ := cmd.Flags().GetBool("dry-run")
		mock, _ := cmd.Flags().GetBool("mock")
		if dryRun || mock {
			mode = GrayCached
		}
	}
	g, err := access(cmd, mode)
	if err != nil {
		return err
	}
	if !r.allows(g) {
		if r.cachedProduct {
			return apperrors.NewValidation(fmt.Sprintf("unknown command %q for %q", r.product, cmd.Root().CommandPath()),
				apperrors.WithReason("gray_not_enabled"), apperrors.WithExecutionStarted(false))
		}
		return apperrors.NewValidation("当前账号未开放", apperrors.WithReason("gray_not_enabled"), apperrors.WithExecutionStarted(false))
	}
	return nil
}

type grayItem struct {
	Name  string `json:"name"`
	Usage string `json:"usage"`
	Path  string `json:"cliPath"`
}

func schemaProductSummary(cmd *cobra.Command, args []string, access GrayAccess) error {
	root := cmd.Root()
	if len(args) != 1 {
		return fmt.Errorf("--summary 需要指定一个产品")
	}
	start, rest, err := root.Find(args)
	if err != nil || start == nil || start.Parent() != root || len(rest) != 0 {
		return fmt.Errorf("未知产品")
	}
	policy := cmdpolicy.For(cmd)
	out := []grayItem{}
	var grants GrayGrants
	loaded := false
	var walk func(*cobra.Command) error
	walk = func(c *cobra.Command) error {
		if c.Hidden {
			return nil
		}
		r := ruleFor(c)
		if r != (grayRule{}) && !loaded {
			if access != nil {
				var err error
				mode := GrayDiscover
				if ruleFor(start).cachedProduct {
					mode = GrayCached
				}
				grants, err = access(cmd, mode)
				if err != nil {
					return err
				}
			}
			loaded = true
		}
		if !r.allows(grants) {
			return nil
		}
		if final, ok := contractfinal.RuntimeContractFinal(c); ok && final.Identity != nil && !final.Identity.IsAlias {
			if policy.State() != cmdpolicy.StateActive {
				out = append(out, grayItem{c.Name(), c.Short, c.CommandPath()})
			} else if decision, found := policy.Lookup(final.Identity.CanonicalPath); found && decision.Allowed {
				out = append(out, grayItem{c.Name(), c.Short, c.CommandPath()})
			}
		}
		for _, child := range c.Commands() {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(start); err != nil {
		return err
	}
	sort.Slice(out, func(i, j int) bool { return strings.Compare(out[i].Path, out[j].Path) < 0 })
	return output.WriteFiltered(cmd.OutOrStdout(), output.ResolveFormat(cmd, output.FormatJSON), out, output.ResolveFields(cmd), output.ResolveJQ(cmd))
}
