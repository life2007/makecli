// [INPUT]: Meta 应用配对、当前身份和 Console 流程模板 POST 接口。
// [OUTPUT]: BPMTemplates 按实际 appKey 查询、校验、修改草稿、发布及启停。
// [POS]: internal/api 的审批配置客户端，保留动态 DSL 数值、请求级版本依据、飞书接入状态和 HTTP 或业务码中的网关异常状态。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
)

type BPMTemplates struct{ client *Client }

// Console 接收实际应用键，不能把 prod 键加 ?appRole=beta 当作已解析的 Beta 键。
func (c *Client) BPMTemplates(ctx context.Context, key, role string) (*BPMTemplates, error) {
	env := EnvProduction
	if role == RoleBeta {
		env = EnvBeta
	} else if role != RoleProd {
		return nil, fmt.Errorf("specify --appRole beta or prod")
	}
	client := c.secretClient() // 调试仅记录路由和耗时，隐藏人员及流程正文。
	client.appRole = ""
	app, err := client.GetAppContext(ctx, key)
	if err != nil {
		return nil, err
	}
	if app.Key != key || app.PairAppKey() == key {
		return nil, fmt.Errorf("unexpected application or pairing for %q", key)
	}
	actual, err := app.KeyForEnv(env)
	if err != nil {
		return nil, err
	}
	return &BPMTemplates{client: client.ForApp(actual)}, nil
}

func (b *BPMTemplates) AppKey() string { return b.client.appKey }

type BPMPage struct {
	Items    []BPMSummary `json:"items"`
	PageNo   int          `json:"pageNo"`
	PageSize int          `json:"pageSize"`
	Total    int64        `json:"total"`
}

type BPMSummary struct {
	FeishuEnabled       *bool              `json:"feishuEnabled,omitempty"`
	FeishuConnectStatus string             `json:"feishuConnectStatus,omitempty"`
	DefinitionID        json.Number        `json:"definitionId,omitempty"`
	BPMKey              string             `json:"bpmKey"`
	Name                string             `json:"name"`
	EntityKey           string             `json:"entityKey"`
	EntityName          string             `json:"entityName,omitempty"`
	Status              string             `json:"status"`
	BindingStatus       string             `json:"bindingStatus,omitempty"`
	CurrentVersion      *BPMVersionSummary `json:"currentVersion,omitempty"`
}

type BPMVersionSummary struct {
	VersionID json.Number `json:"versionId"`
	VersionNo int         `json:"versionNo"`
}

type BPMEntity struct {
	EntityKey  string `json:"entityKey"`
	EntityName string `json:"entityName"`
}

type BPMDetail struct {
	FeishuEnabled       *bool        `json:"feishuEnabled,omitempty"`
	FeishuConnectStatus string       `json:"feishuConnectStatus,omitempty"`
	DefinitionID        json.Number  `json:"definitionId"`
	Name                string       `json:"name"`
	Status              string       `json:"definitionStatus"`
	CanManage           bool         `json:"canManage"`
	Revision            string       `json:"revision"`
	Current             *BPMVersion  `json:"currentVersion"`
	Draft               *BPMVersion  `json:"draftVersion"`
	History             []BPMVersion `json:"historicalVersions"`
}

type BPMVersion struct {
	BPMVersionSummary
	Status     string         `json:"status"`
	Definition map[string]any `json:"definition"`
}

type BPMValidation struct {
	Valid       *bool           `json:"valid"`
	Diagnostics json.RawMessage `json:"diagnostics"`
}

func (b *BPMTemplates) List(ctx context.Context, keyword string, page, size int) (*BPMPage, error) {
	body := map[string]any{"appKey": b.AppKey(), "pageNo": page, "pageSize": size}
	if keyword != "" {
		body["keyword"] = keyword
	}
	var result BPMPage
	if err := b.post(ctx, "list", "", body, &result); err != nil {
		return nil, err
	}
	if result.Items == nil || result.PageNo != page || result.PageSize < 1 || result.Total < 0 {
		return nil, fmt.Errorf("invalid BPM list page")
	}
	return &result, nil
}

func (b *BPMTemplates) Unbound(ctx context.Context) ([]BPMEntity, error) {
	var result []BPMEntity
	err := b.post(ctx, "unbound-entities", "", map[string]string{"appKey": b.AppKey()}, &result)
	return result, err
}

func (b *BPMTemplates) Get(ctx context.Context, key string) (*BPMDetail, error) {
	var result BPMDetail
	err := b.post(ctx, "get", "", map[string]string{"appKey": b.AppKey(), "bpmKey": key}, &result)
	return &result, err
}

func (b *BPMTemplates) CheckName(ctx context.Context, name string) (bool, error) {
	var available bool
	err := b.post(ctx, "name/check", "", map[string]string{"appKey": b.AppKey(), "name": name}, &available)
	return available, err
}

func (b *BPMTemplates) Validate(ctx context.Context, definition map[string]any) (*BPMValidation, error) {
	var result BPMValidation
	if err := b.post(ctx, "validate", "", definition, &result); err != nil {
		return nil, err
	}
	if result.Valid == nil {
		return nil, fmt.Errorf("BPM validation response has no data.valid")
	}
	return &result, nil
}

func (b *BPMTemplates) Create(ctx context.Context, name string, definition map[string]any) (string, error) {
	// 只在完整定义中传表单标识。旧服务缺少必填的顶层 entityKey 时会拒绝，避免误建空流程。
	body := map[string]any{"appKey": b.AppKey(), "name": name, "definition": definition}
	var result struct {
		BPMKey string `json:"bpmKey"`
	}
	if err := b.post(ctx, "create", "", body, &result); err != nil {
		return "", err
	}
	if strings.TrimSpace(result.BPMKey) == "" {
		return "", &AmbiguousResponseError{HTTPStatus: http.StatusOK, Err: fmt.Errorf("BPM create response has no bpmKey")}
	}
	return result.BPMKey, nil
}

func (b *BPMTemplates) Save(ctx context.Context, definition map[string]any, revision string) error {
	return b.post(ctx, "draft/save", revision, definition, nil)
}

func (b *BPMTemplates) Publish(ctx context.Context, definition map[string]any, revision string) error {
	return b.post(ctx, "publish", revision, definition, nil)
}

func (b *BPMTemplates) SetStatus(ctx context.Context, key, status string) error {
	return b.post(ctx, "status", "", map[string]string{"appKey": b.AppKey(), "bpmKey": key, "status": status}, nil)
}

type bpmResponse struct {
	Code       *int
	Msg        string
	Data       json.RawMessage
	httpStatus int
}

func (r *bpmResponse) setHTTPStatus(status int) { r.httpStatus = status }

func (b *BPMTemplates) post(ctx context.Context, op, revision string, body, data any) error {
	client := b.client
	if op == "draft/save" || op == "publish" {
		if strings.TrimSpace(revision) == "" {
			return fmt.Errorf("missing BPM revision")
		}
		// Headers 由同一身份的全部读写请求共享，仅本次写入附带原版本。
		client = b.client.ForApp(b.AppKey())
		client.headers = make(map[string]string, len(b.client.headers)+1)
		maps.Copy(client.headers, b.client.headers)
		client.headers["X-Make-Bpm-Revision"] = revision
	}
	var res bpmResponse
	err := client.requestContext(ctx, http.MethodPost, "", "/console/v1/bpm/templates/"+op, body, &res)
	unknown := func(message string) error {
		return &AmbiguousResponseError{HTTPStatus: res.httpStatus, Err: fmt.Errorf("BPM %s: %s (HTTP %d)", op, message, res.httpStatus)}
	}
	// 滚动发布期间网关可能返回纯文本。写入结果仍需回读，不能按解析失败直接重发。
	if isAmbiguousGatewayCode(res.httpStatus) || res.httpStatus == http.StatusServiceUnavailable {
		return unknown("gateway error")
	}
	if err != nil {
		return err
	}
	if res.Code != nil && (isAmbiguousGatewayCode(*res.Code) || *res.Code == http.StatusServiceUnavailable) {
		return unknown(fmt.Sprintf("gateway error %d", *res.Code))
	}
	if res.httpStatus != http.StatusOK || (res.Code != nil && *res.Code != http.StatusOK) {
		msg := sanitizeServerMessage(res.Msg, [][2]string{{"Authorization", "Bearer " + client.token}})
		if res.httpStatus != http.StatusOK {
			return fmt.Errorf("BPM %s: HTTP %d %s", op, res.httpStatus, msg)
		}
		return fmt.Errorf("BPM %s: %s (%d)", op, msg, *res.Code)
	}
	if res.Code == nil {
		return unknown("missing code")
	}
	// 旧版启停可能返回空 data，写入结果统一由详情回读确认。
	if data == nil {
		return nil
	}
	if len(res.Data) == 0 || bytes.Equal(res.Data, []byte("null")) {
		return unknown("missing data")
	}
	dec := json.NewDecoder(bytes.NewReader(res.Data))
	dec.UseNumber()
	if err := dec.Decode(data); err != nil {
		return unknown("invalid data: " + err.Error())
	}
	return nil
}
