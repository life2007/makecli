// [INPUT]: 编辑前后的 Make.BPM JSON 定义。
// [OUTPUT]: 稳定排序的节点、连线及其他配置变更。
// [POS]: cmd/bpm 的预览、发布复核与写后核对共用同一套比较规则。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type bpmChange struct {
	Op     string `json:"op"`
	Path   string `json:"path"`
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

func bpmChanges(before, after map[string]any) []bpmChange {
	changes := []bpmChange{}
	if before == nil {
		return append(changes, bpmChange{Op: "add", Path: "$", After: after})
	}
	bpmCompare(&changes, "$", before, after)
	return changes
}

func bpmCompare(changes *[]bpmChange, path string, before, after any) {
	switch a := before.(type) {
	case map[string]any:
		if b, ok := after.(map[string]any); ok {
			keys := maps.Clone(a)
			maps.Copy(keys, b)
			for _, key := range slices.Sorted(maps.Keys(keys)) {
				left, was := a[key]
				right, now := b[key]
				child := path + "." + key
				switch {
				case !was:
					*changes = append(*changes, bpmChange{"add", child, nil, right})
				case !now:
					*changes = append(*changes, bpmChange{"remove", child, left, nil})
				default:
					bpmCompare(changes, child, left, right)
				}
			}
			return
		}
	case []any:
		if b, ok := after.([]any); ok {
			if path == "$.properties.flowNodes" && compareBPMNodes(changes, path, a, b) {
				return
			}
			// BpmDslRawParser 会把 *Ids、*IdList 中的十进制字符串读成 Long。
			lower := strings.ToLower(path)
			ids := strings.HasSuffix(lower, "ids") || strings.HasSuffix(lower, "idlist")
			for i := range max(len(a), len(b)) {
				child := fmt.Sprintf("%s[%d]", path, i)
				switch {
				case i >= len(a):
					*changes = append(*changes, bpmChange{"add", child, nil, b[i]})
				case i >= len(b):
					*changes = append(*changes, bpmChange{"remove", child, a[i], nil})
				case ids:
					bpmCompare(changes, child, bpmID(a[i]), bpmID(b[i]))
				default:
					bpmCompare(changes, child, a[i], b[i])
				}
			}
			return
		}
	default:
		if before == after {
			return
		}
	}
	*changes = append(*changes, bpmChange{"replace", path, before, after})
}

func bpmID(value any) any {
	if s, ok := value.(string); ok {
		if id, err := strconv.ParseInt(s, 10, 64); err == nil {
			return json.Number(strconv.FormatInt(id, 10))
		}
	}
	return value
}

// 节点按 key 对齐，避免在首部新增节点后把其余节点全部报告成替换。连线仍严格按数组顺序。
func compareBPMNodes(changes *[]bpmChange, path string, before, after []any) bool {
	index := func(nodes []any) map[string]any {
		result := make(map[string]any, len(nodes))
		for _, item := range nodes {
			node, _ := item.(map[string]any)
			key, _ := node["key"].(string)
			if key == "" || result[key] != nil {
				return nil
			}
			result[key] = node
		}
		return result
	}
	a, b := index(before), index(after)
	if a == nil || b == nil {
		return false
	}
	common := func(nodes []any, other map[string]any) []string {
		var order []string
		for _, item := range nodes {
			key := item.(map[string]any)["key"].(string)
			if other[key] != nil {
				order = append(order, key)
			}
		}
		return order
	}
	if x, y := common(before, b), common(after, a); !slices.Equal(x, y) {
		*changes = append(*changes, bpmChange{"reorder", path, x, y})
	}
	bpmCompare(changes, path, a, b)
	return true
}
