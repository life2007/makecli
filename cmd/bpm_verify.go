// [INPUT]: 原版本、写入内容和同一身份读到的最新详情。
// [OUTPUT]: 已核实的操作回执，或带差异的待核对、结果未知时的回读提示。
// [POS]: cmd/bpm 的写后校验，仅发查询请求，不自动重试写入。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/qfeius/makecli/internal/api"
)

// 新建丢失响应时没有 bpmKey，按应用内唯一的绑定表单查找，不能按同名流程猜测。
func (s *bpmSession) findCreation(ctx context.Context, entity string) (string, error) {
	var key string
	for page := 1; ; page++ {
		p, err := s.templates.List(ctx, "", page, 100)
		if err != nil {
			return "", err
		}
		for _, item := range p.Items {
			if item.EntityKey != entity {
				continue
			}
			if key != "" || item.BPMKey == "" {
				return "", fmt.Errorf("无法唯一定位绑定流程")
			}
			key = item.BPMKey
		}
		if int64(page)*int64(p.PageSize) >= p.Total {
			break
		}
		if len(p.Items) == 0 {
			return "", fmt.Errorf("流程列表分页不完整")
		}
	}
	if key == "" {
		return "", fmt.Errorf("尚未查到已绑定流程")
	}
	return key, nil
}

func (s *bpmSession) verify(ctx context.Context, f *bpmFile, previous *api.BPMDetail, writeErr error) error {
	var unknown *api.AmbiguousResponseError
	if writeErr != nil && !errors.As(writeErr, &unknown) {
		return writeErr
	}
	failure := func(err error) error {
		if f.Action == "update" {
			if unknown != nil {
				return fmt.Errorf("草稿校验已通过，保存结果未知（%v），请用 bpm get %s --from draft 核对内容，勿重复提交: %w", writeErr, f.Key, err)
			}
			return fmt.Errorf("已保存，待核对，请用 bpm get %s --from draft 检查草稿: %w", f.Key, err)
		}
		if unknown != nil {
			return fmt.Errorf("%s 结果未知（%v），请核对远端状态，勿重复提交: %w", f.Action, writeErr, err)
		}
		label := "已保存，待核对"
		if f.Action == "publish" {
			label = "发布请求已受理，待核对"
		}
		if f.Action == "enable" || f.Action == "disable" {
			label = "启停请求已受理，待核对"
		}
		return fmt.Errorf("%s，请用 bpm get %s 检查实际版本: %w", label, f.Key, err)
	}
	if f.Action == "create" {
		if f.Key == "" {
			key, err := s.findCreation(ctx, f.Definition["entityKey"].(string))
			if err != nil {
				return failure(err)
			}
			f.Key = key
		}
		f.Definition = maps.Clone(f.Definition)
		f.Definition["key"] = f.Key
	}
	d, err := s.detail(ctx, f.Key, true)
	if err != nil {
		return failure(err)
	}
	actual, source := bpmView(d)
	if f.Action == "create" || f.Action == "update" {
		actual, source = bpmEditBase(d)
	}
	changes := bpmChanges(f.Definition, actual.Definition)
	result := s.result(d, actual, source)
	if err := f.checkVersions(previous, d); err != nil || len(changes) > 0 {
		if err == nil {
			err = fmt.Errorf("回读的流程内容不一致")
		}
		result["verified"], result["changes"], result["reason"] = false, changes, err.Error()
		if outErr := writeJSONTo(s.out, result); outErr != nil {
			return failure(outErr)
		}
		return failure(err)
	}
	result["verified"], result["revision"] = true, d.Revision
	if unknown != nil {
		result["recovered"] = true
	}
	return writeJSONTo(s.out, result)
}

func sameBPMVersion(a, b *api.BPMVersion) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.BPMVersionSummary == b.BPMVersionSummary && a.Status == b.Status && len(bpmChanges(a.Definition, b.Definition)) == 0
}

func (f *bpmFile) checkVersions(previous, now *api.BPMDetail) error {
	if previous != nil && previous.DefinitionID != now.DefinitionID {
		return fmt.Errorf("流程标识已改变")
	}
	switch f.Action {
	case "create":
		if now.Name != f.Name || now.Status != "DISABLED" || now.Current != nil || now.Draft == nil || now.Draft.VersionNo != 1 || now.Draft.Status != "SAVED" {
			return fmt.Errorf("未确认新建的 V1 草稿、名称及关闭状态")
		}
	case "update":
		if previous.Status != now.Status || !sameBPMVersion(previous.Current, now.Current) {
			return fmt.Errorf("保存时当前已发布版本或启停状态改变")
		}
		if now.Draft == nil || now.Draft.Status != "SAVED" {
			return fmt.Errorf("未查到保存后的草稿")
		}
		if previous.Draft != nil && previous.Draft.BPMVersionSummary != now.Draft.BPMVersionSummary {
			return fmt.Errorf("草稿版本已改变")
		}
		if now.Current != nil && (now.Draft.VersionNo <= now.Current.VersionNo || now.Draft.VersionID == now.Current.VersionID) {
			return fmt.Errorf("草稿版本与当前已发布版本冲突")
		}
	case "publish":
		if now.Status != "ENABLED" || now.Draft != nil || now.Current == nil || now.Current.Status != "DEPLOYED" || now.Current.BPMVersionSummary != previous.Draft.BPMVersionSummary {
			return fmt.Errorf("未确认已复核的 V%d 发布并启用", previous.Draft.VersionNo)
		}
	case "enable", "disable":
		status := "DEPLOYED"
		if f.Action == "disable" {
			status = "RETIRED"
		}
		if now.Status != bpmTargetStatus(f.Action) || now.Current == nil || now.Current.Status != status || now.Current.BPMVersionSummary != previous.Current.BPMVersionSummary || !sameBPMVersion(previous.Draft, now.Draft) {
			return fmt.Errorf("启停状态不符或当前版本、草稿已变化")
		}
	}
	return nil
}
