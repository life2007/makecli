// [INPUT]: 带目标环境和 revision 的审批文件或已复核的草稿。
// [OUTPUT]: 两种编辑预览、草稿写入、确认发布和单独启停，校验和冲突恢复提示。
// [POS]: cmd/bpm 写入编排，业务规则和并发检查由 Console、Workflow 裁决。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/qfeius/makecli/internal/api"
)

// 草稿可以原地修改。除了 revision，导出时保留身份与版本用于识别已经成功的重复提交。
type bpmBaseVersion struct {
	DefinitionID string `json:"definitionId"`
	Status       string `json:"status"`
	CurrentID    string `json:"currentVersionId,omitempty"`
	DraftID      string `json:"draftVersionId,omitempty"`
	DraftNo      int    `json:"draftVersionNo,omitempty"`
}

func bpmBaseOf(d *api.BPMDetail) *bpmBaseVersion {
	base := &bpmBaseVersion{DefinitionID: d.DefinitionID.String(), Status: d.Status}
	if d.Current != nil {
		base.CurrentID = d.Current.VersionID.String()
	}
	if d.Draft != nil {
		base.DraftID = d.Draft.VersionID.String()
		base.DraftNo = d.Draft.VersionNo
	}
	return base
}

func (b *bpmBaseVersion) matchesSaved(d *api.BPMDetail) bool {
	if b == nil || d.Draft == nil || d.Draft.Status != "SAVED" {
		return false
	}
	now := bpmBaseOf(d)
	// 首次编辑已发布版本时，原文件还没有分配草稿号。
	if b.DraftID == "" && d.Current != nil && d.Draft.VersionNo > d.Current.VersionNo && d.Draft.VersionID != d.Current.VersionID {
		now.DraftID, now.DraftNo = "", 0
	}
	return *b == *now
}

func (s *bpmSession) unchanged(d *api.BPMDetail) error {
	v, source := bpmEditBase(d)
	result := s.result(d, v, source)
	result["verified"], result["unchanged"], result["revision"] = true, true, d.Revision
	return writeJSONTo(s.out, result)
}

func (s *bpmSession) load(path string) (*bpmFile, error) {
	var f bpmFile
	if err := decodeJSONFlag("file", "@"+path, &f); err != nil {
		return nil, err
	}
	if f.bpmTarget != s.bpmTarget || f.Definition["appKey"] != s.AppKey {
		return nil, fmt.Errorf("文件与当前 context、appRole 或实际 appKey 不匹配，请用 bpm list 核对目标")
	}
	entity, _ := f.Definition["entityKey"].(string)
	if f.Definition["type"] != "Make.BPM" || strings.TrimSpace(entity) == "" {
		return nil, fmt.Errorf("definition 需要 Make.BPM 和 entityKey")
	}
	_, hasKey := f.Definition["key"]
	switch f.Action {
	case "create":
		f.Name = strings.TrimSpace(f.Name)
		if f.Name == "" || hasKey || f.Key != "" || f.Revision != "" || f.Base != nil {
			return nil, fmt.Errorf("新建需要 name，不能指定 bpmKey、definition.key、revision 或 base")
		}
	case "update":
		if strings.TrimSpace(f.Key) == "" || f.Definition["key"] != f.Key || strings.TrimSpace(f.Revision) == "" || f.Name != "" {
			return nil, fmt.Errorf("修改需要匹配的 bpmKey、definition.key 和原 revision，请用 bpm get --from draft --out 导出")
		}
	default:
		return nil, fmt.Errorf("action 必须为 create 或 update")
	}
	return &f, nil
}

func (s *bpmSession) checkNew(ctx context.Context, f *bpmFile) error {
	available, err := s.templates.CheckName(ctx, f.Name)
	if err != nil {
		return err
	}
	if !available {
		return fmt.Errorf("流程名称已被使用，请更换名称")
	}
	entities, err := s.templates.Unbound(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(entities, func(e api.BPMEntity) bool { return e.EntityKey == f.Definition["entityKey"] }) {
		return fmt.Errorf("目标表单不在可用的未绑定列表中，请用 bpm list 核对已有流程")
	}
	return nil
}

func (s *bpmSession) prepare(ctx context.Context, o *bpmOptions, save bool) error {
	f, err := s.load(o.file)
	if err != nil {
		return err
	}
	var previous *api.BPMDetail
	var before map[string]any
	preview := f.Definition
	if f.Action == "create" {
		if err := s.checkNew(ctx, f); err != nil {
			return err
		}
		preview = maps.Clone(f.Definition)
		preview["key"] = "bpm_preview" // 仅校验要求 key。实际创建交给服务端分配。
	} else {
		previous, err = s.detail(ctx, f.Key, true)
		if err != nil {
			return err
		}
		base, _ := bpmEditBase(previous)
		if f.Definition["entityKey"] != viewEntity(base) {
			return fmt.Errorf("不能修改原流程绑定的表单")
		}
		before = base.Definition
		if f.Revision != previous.Revision {
			changes := bpmChanges(before, f.Definition)
			if save && len(changes) == 0 && f.Base.matchesSaved(previous) {
				return s.unchanged(previous)
			}
			if err := writeJSONTo(s.out, map[string]any{"conflict": true, "bpmKey": f.Key, "changes": changes}); err != nil {
				return err
			}
			return fmt.Errorf("流程 revision 已变化，请保留原文件，用 bpm get %s --from draft --out <新文件> 重新导出，核对差异后再修改", f.Key)
		}
	}
	validation, err := s.templates.Validate(ctx, preview)
	if err != nil {
		return err
	}
	if !save || !*validation.Valid {
		result := map[string]any{
			"context": s.Context, "appRole": s.Role, "appKey": s.AppKey, "action": f.Action,
			"valid": *validation.Valid, "diagnostics": validation.Diagnostics,
		}
		if f.Key != "" {
			result["bpmKey"] = f.Key
		}
		if o.diff {
			result["changes"] = bpmChanges(before, f.Definition)
		}
		if err := writeJSONTo(s.out, result); err != nil {
			return err
		}
		if !*validation.Valid {
			return fmt.Errorf("流程校验未通过，未写入。请按 diagnostics 核对节点和字段，修正后用 bpm validate -f <文件> --diff 复查")
		}
		return nil
	}
	if previous == nil {
		f.Key, err = s.templates.Create(ctx, f.Name, f.Definition)
	} else {
		if previous.Draft == nil && previous.Current != nil && previous.Current.Status == "DEPLOYED" && previous.Status == "ENABLED" && len(bpmChanges(before, f.Definition)) == 0 {
			return s.unchanged(previous)
		}
		err = s.templates.Save(ctx, f.Definition, f.Revision)
	}
	return s.verify(ctx, f, previous, err)
}

func (s *bpmSession) activate(ctx context.Context, key, op, revision string) error {
	d, err := s.detail(ctx, key, true)
	if err != nil {
		return err
	}
	f := &bpmFile{Action: op, Key: key}
	if op == "publish" {
		if revision != d.Revision {
			return fmt.Errorf("待发布版本已变化，重新执行 bpm get --from draft --diff-current 并确认")
		}
		if d.Draft == nil || (d.Draft.Status != "SAVED" && d.Draft.Status != "DEPLOY_FAILED") {
			return fmt.Errorf("没有可发布的草稿，请先核对草稿状态")
		}
		f.Definition = d.Draft.Definition
		err = s.templates.Publish(ctx, f.Definition, revision)
	} else {
		if !bpmPublished(d.Current) {
			return fmt.Errorf("没有当前已发布版本，请先发布")
		}
		f.Definition = d.Current.Definition
		err = s.templates.SetStatus(ctx, key, bpmTargetStatus(op))
	}
	return s.verify(ctx, f, d, err)
}

func bpmTargetStatus(op string) string {
	if op == "disable" {
		return "DISABLED"
	}
	return "ENABLED"
}
