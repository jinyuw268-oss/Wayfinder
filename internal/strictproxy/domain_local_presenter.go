package strictproxy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// The private interaction is held by the local host, independently of its
// authenticated session. OpenDomainReview displays this full text to that
// human and returns only the handle belonging to that display. It must not
// persist the text, use a generic input file or fabricate a human action.
type DomainLocalPrivateInteraction interface {
	OpenDomainReview(context.Context, string) (DomainLocalReviewPrompt, error)
}
type DomainLocalReviewPrompt interface {
	AwaitDomainAction(context.Context) (DomainLocalReviewAction, error)
	Dismiss()
}
type DomainLocalReviewAction uint8

const (
	DomainLocalActionConfirm DomainLocalReviewAction = iota + 1
	DomainLocalActionCancel
	DomainLocalActionExit
)

type DomainLocalHumanPresenter struct {
	local  DomainLocalPrivateInteraction
	life   context.Context
	cancel context.CancelFunc
	busy   atomic.Bool
}

var _ DomainLocalPresenter = (*DomainLocalHumanPresenter)(nil)

func NewDomainLocalHumanPresenter(ctx context.Context, local DomainLocalPrivateInteraction) (*DomainLocalHumanPresenter, error) {
	if !domainContext(ctx) || nilLocalSource(local) {
		return nil, errDomainOwner
	}
	life, cancel := context.WithCancel(ctx)
	return &DomainLocalHumanPresenter{local: local, life: life, cancel: cancel}, nil
}
func (p *DomainLocalHumanPresenter) Context() context.Context {
	if p == nil {
		return nil
	}
	return p.life
}
func (p *DomainLocalHumanPresenter) Close() {
	if p != nil && p.cancel != nil {
		p.cancel()
	}
}

func localPromptError(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	// Host-specific diagnostics may include rule names or confidential
	// session details. Never log or propagate them into product reports.
	return errDomainOwner
}

func (p *DomainLocalHumanPresenter) PresentDomainReview(ctx context.Context, v DomainLocalReviewPreview, confirm func(DomainLocalReviewPreview) error) error {
	if p == nil || !domainContext(ctx) || !domainContext(p.life) || nilLocalSource(p.local) || confirm == nil || !p.busy.CompareAndSwap(false, true) {
		return errDomainOwner
	}
	defer p.busy.Store(false)
	retained := cloneDomainReviewPreview(v)
	text, err := renderLocalDomainReview(retained)
	if err != nil {
		return errDomainOwner
	}
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.life, cancel)
	defer func() { stop(); cancel() }()
	if !domainContext(call) || !domainContext(p.life) {
		return context.Canceled
	}
	prompt, err := p.local.OpenDomainReview(call, text)
	if !nilLocalSource(prompt) {
		defer prompt.Dismiss()
	}
	if err != nil {
		return localPromptError(err)
	}
	if nilLocalSource(prompt) {
		return errDomainOwner
	}
	if !domainContext(call) || !domainContext(p.life) {
		return context.Canceled
	}
	// One exact, private prompt is read once. No returned text, boolean,
	// configured default or unrecognized action is itself a confirmation.
	action, err := prompt.AwaitDomainAction(call)
	if err != nil {
		return localPromptError(err)
	}
	if !domainContext(call) || !domainContext(p.life) {
		return context.Canceled
	}
	switch action {
	case DomainLocalActionCancel:
		return context.Canceled
	case DomainLocalActionExit:
		p.Close()
		return context.Canceled
	case DomainLocalActionConfirm:
		// Keep the exact originally rendered checkpoint and never accept
		// replacement rules from the interaction or from an action response.
		if err := confirm(cloneDomainReviewPreview(retained)); err != nil {
			return localPromptError(err)
		}
		return nil
	default:
		return errDomainOwner
	}
}

func localRuleScope(s dp.Scope) string {
	switch s {
	case dp.Exact:
		return "精确匹配（仅该域名）"
	case dp.Descendants:
		return "仅子域（不含该域名本身）"
	default:
		return "未识别范围"
	}
}
func localRuleVersion(v string) string {
	if v == "" {
		return "未启用"
	}
	return v
}
func localRuleSection(b *strings.Builder, title string, rs []dp.Rule, exceptions []string) {
	fmt.Fprintln(b, title)
	if len(rs) == 0 {
		fmt.Fprintln(b, "  无规则")
	}
	for _, r := range rs {
		fmt.Fprintf(b, "  %s｜%s\n", r.Name, localRuleScope(r.Scope))
	}
	fmt.Fprintln(b, "  例外（仅列明精确域名）：")
	if len(exceptions) == 0 {
		fmt.Fprintln(b, "    无例外")
	}
	for _, e := range exceptions {
		fmt.Fprintf(b, "    %s\n", e)
	}
}
func localSameName(rs []dp.Rule, name string) []dp.Rule {
	var found []dp.Rule
	for _, r := range rs {
		if r.Name == name {
			found = append(found, r)
		}
	}
	return found
}
func localRuleChanges(b *strings.Builder, before, after []dp.Rule, oldExceptions, newExceptions []string) {
	fmt.Fprintln(b, "规则变化：")
	modified := map[dp.Rule]bool{}
	for _, r := range before {
		if slices.Contains(after, r) {
			fmt.Fprintf(b, "  保留｜%s｜%s\n", r.Name, localRuleScope(r.Scope))
			continue
		}
		prior, next := localSameName(before, r.Name), localSameName(after, r.Name)
		if len(prior) == 1 && len(next) == 1 {
			fmt.Fprintf(b, "  修改范围｜%s｜%s → %s\n", r.Name, localRuleScope(r.Scope), localRuleScope(next[0].Scope))
			modified[next[0]] = true
			continue
		}
		fmt.Fprintf(b, "  删除｜%s｜%s\n", r.Name, localRuleScope(r.Scope))
	}
	for _, r := range after {
		if !slices.Contains(before, r) && !modified[r] {
			fmt.Fprintf(b, "  新增｜%s｜%s\n", r.Name, localRuleScope(r.Scope))
		}
	}
	if len(before)+len(after) == 0 {
		fmt.Fprintln(b, "  无规则变化")
	}
	fmt.Fprintln(b, "例外变化：")
	for _, e := range oldExceptions {
		if slices.Contains(newExceptions, e) {
			fmt.Fprintf(b, "  保留例外｜%s\n", e)
		} else {
			fmt.Fprintf(b, "  删除例外｜%s\n", e)
		}
	}
	for _, e := range newExceptions {
		if !slices.Contains(oldExceptions, e) {
			fmt.Fprintf(b, "  新增例外｜%s\n", e)
		}
	}
	if len(oldExceptions)+len(newExceptions) == 0 {
		fmt.Fprintln(b, "  无例外变化")
	}
}

// This renders both complete normalized checkpoints and the exact difference,
// not a count-only summary. All strings stay inside the private interaction.
func renderLocalDomainReview(v DomainLocalReviewPreview) (string, error) {
	if !idPattern.MatchString(v.Device) || v.Principal == "" || v.ConfigRevision == 0 {
		return "", errDomainOwner
	}
	if _, e := dp.BindLocalReview(v.Base, v.Draft, v.Operation); e != nil {
		return "", errDomainOwner
	}
	old, e := dp.BuildLocalPlan(v.Base.Current.Config)
	if e != nil {
		return "", errDomainOwner
	}
	next, e := dp.BuildLocalPlan(v.Draft.Current.Config)
	if e != nil {
		return "", errDomainOwner
	}
	br, be := old.Counters()
	ar, ae := next.Counters()
	if br != v.BeforeRules || be != v.BeforeExceptions || ar != v.AfterRules || ae != v.AfterExceptions {
		return "", errDomainOwner
	}
	operation := "编辑规则"
	if v.Operation == dp.ReviewLocalRollback {
		operation = "回退到上一版"
	} else if v.Base.Revision == 0 {
		operation = "新建规则"
	}
	var b strings.Builder
	if v.Recovery {
		if v.Operation != dp.ReviewLocalEdit || v.Base.Revision != 0 || ar == 0 || br != 0 {
			return "", errDomainOwner
		}
		operation = "恢复保护并重新授权"
		fmt.Fprintln(&b, "恢复时旧授权和旧规则不可复用。下方原规则为空仅表示重新登记，保护标记会保留。新实例通过独立核验前保持阻断。")
	}
	fmt.Fprintln(&b, "状态：待人工确认；尚未提交、未安装、未验证实际拒绝。")
	fmt.Fprintf(&b, "设备：%s\n操作：%s\n设置代次：%d\n", v.Device, operation, v.ConfigRevision)
	fmt.Fprintf(&b, "原规则修订：%d\n原规则版本：%s\n拟规则修订：%d\n拟规则版本：%s\n", v.Base.Revision, localRuleVersion(v.Base.Current.Version), v.Draft.Revision, localRuleVersion(v.Draft.Current.Version))
	fmt.Fprintf(&b, "规则数量：%d → %d\n例外数量：%d → %d\n", br, ar, be, ae)
	base, draft := v.Base.Current.Config, v.Draft.Current.Config
	localRuleSection(&b, "原完整规则：", base.Rules, base.Exceptions)
	localRuleSection(&b, "拟完整规则：", draft.Rules, draft.Exceptions)
	localRuleChanges(&b, base.Rules, draft.Rules, base.Exceptions, draft.Exceptions)
	fmt.Fprintln(&b, "仅确认本次完整展示的规则。请选择明确确认、取消或退出编辑。")
	return b.String(), nil
}
