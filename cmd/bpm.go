// [INPUT]: Cobra 参数、应用清单、profile 与 Console 模板详情。
// [OUTPUT]: makecli bpm 命令组、可见列表及查询提示、飞书接入状态、单版本详情与带版本的编辑文件。
// [POS]: cmd 审批配置入口，按当前身份和配对应用限定流程操作范围。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/qfeius/makecli/internal/api"
	"github.com/spf13/cobra"
)

func init() { rootCmd.AddCommand(newBPMCmd()) }

type bpmOptions struct {
	app, role, output string
	keyword           string
	page, size        int
	unbound           bool
	from, out         string
	diffCurrent       bool
	file, revision    string
	diff, confirm     bool
}

func newBPMCmd() *cobra.Command {
	var o bpmOptions
	root := &cobra.Command{
		Use: "bpm", Short: "Configure approval workflows",
		Long:    "Manage Console approval templates for the selected application. Saving only changes the draft. Publishing enables the reviewed version immediately.",
		Example: "  makecli bpm list --app project\n  makecli bpm get close --app project --from draft --out approval.json",
		Args:    groupArgs(true), SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	flags := root.PersistentFlags()
	flags.StringVar(&o.app, "app", "", "application key (defaults to apps/dsl/app.yaml in the project)")
	flags.StringVar(&o.role, "appRole", api.RoleBeta, "target app environment: beta or prod")
	flags.StringVar(&o.output, "output", outputJSON, "output format: json only")
	add := func(use, short, example string, n int) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Example: "  makecli bpm " + example + " --app project", Args: cobra.ExactArgs(n), SilenceUsage: true, RunE: o.run}
		root.AddCommand(cmd)
		return cmd
	}
	list := add("list", "List visible workflows or unbound forms", "list --keyword close", 0)
	list.Flags().StringVar(&o.keyword, "keyword", "", "search workflow names and forms")
	list.Flags().BoolVar(&o.unbound, "unbound", false, "list all forms without an approval workflow")
	list.Flags().IntVar(&o.page, "page", 1, "page number")
	list.Flags().IntVar(&o.size, "size", 20, "results per page (1-100)")
	for _, flag := range []string{"keyword", "page", "size"} {
		list.MarkFlagsMutuallyExclusive("unbound", flag)
	}
	get := add("get <key>", "Read the current configuration or export the editable draft", "get close --from draft --diff-current", 1)
	get.Flags().StringVar(&o.from, "from", "current", "current, or draft for managers (uses current as the edit base if no draft exists)")
	get.Flags().StringVar(&o.out, "out", "", "write an editable JSON file with --from draft (path must be new)")
	get.Flags().BoolVar(&o.diffCurrent, "diff-current", false, "show all pending publication changes and revision with --from draft")
	validate := add("validate", "Validate a complete draft without saving", "validate -f approval.json --diff", 0)
	validate.Flags().BoolVar(&o.diff, "diff", false, "compare to the latest edit base without saving")
	save := add("save", "Save and verify a draft without publishing", "save -f approval.json", 0)
	for _, cmd := range []*cobra.Command{validate, save} {
		cmd.Flags().StringVarP(&o.file, "file", "f", "", "JSON edit file with action create or update")
		_ = cmd.MarkFlagRequired("file")
		cmd.Long = cmd.Short + ". For updates, edit only definition in a file exported by get --from draft --out. To create, set action=create, context, appRole, the resolved appKey, name and a Make.BPM definition without key. Use list --unbound to find eligible forms."
	}
	publish := add("publish <key>", "Publish and immediately enable the confirmed draft", `publish close --revision "$REVISION" --confirm`, 1)
	publish.Flags().StringVar(&o.revision, "revision", "", "revision reviewed with get --from draft --diff-current")
	publish.Flags().BoolVar(&o.confirm, "confirm", false, "confirm all pending changes and activation")
	add("enable <key>", "Resume the current published version without publishing a draft", "enable close", 1)
	add("disable <key>", "Stop new requests and keep active instances and drafts", "disable close", 1)
	return root
}

type bpmTarget struct {
	Context string `json:"context"`
	Role    string `json:"appRole"`
	AppKey  string `json:"appKey"`
}

type bpmFile struct {
	bpmTarget
	Action     string          `json:"action"`
	Name       string          `json:"name,omitempty"`
	Key        string          `json:"bpmKey,omitempty"`
	Revision   string          `json:"revision,omitempty"`
	Base       *bpmBaseVersion `json:"base,omitempty"`
	Definition map[string]any  `json:"definition"`
}

type bpmSession struct {
	bpmTarget
	templates *api.BPMTemplates
	server    string
	out       io.Writer
}

func (o *bpmOptions) run(cmd *cobra.Command, args []string) error {
	if cmd.Name() == "publish" && (!o.confirm || strings.TrimSpace(o.revision) == "") {
		return fmt.Errorf("复核全部草稿变化并确认发布即启用后，请同时传 --revision 和 --confirm")
	}
	if o.output != outputJSON {
		return fmt.Errorf("use --output json")
	}
	if o.page < 1 || o.size < 1 || o.size > 100 {
		return fmt.Errorf("page must be positive and size must be 1–100")
	}
	if o.from != "draft" && (o.from != "current" || o.diffCurrent || o.out != "") {
		return fmt.Errorf("use --from current to view or --from draft to export or compare")
	}
	var key string
	if len(args) > 0 {
		key = strings.TrimSpace(args[0])
		if key == "" {
			return fmt.Errorf("missing bpmKey")
		}
	}
	app, err := appKeyFromFlagOrManifest(o.app)
	if err != nil {
		return err
	}
	client, endpoint, err := profileClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	bpm, err := client.BPMTemplates(ctx, app, o.role)
	if err != nil {
		return err
	}
	s := bpmSession{
		bpmTarget: bpmTarget{Context: endpoint.context, Role: o.role, AppKey: bpm.AppKey()},
		templates: bpm, server: strings.TrimSuffix(endpoint.server, apiGatewayPath), out: cmd.OutOrStdout(),
	}
	switch cmd.Name() {
	case "list":
		return s.list(ctx, o)
	case "get":
		return s.get(ctx, key, o)
	case "validate", "save":
		return s.prepare(ctx, o, cmd.Name() == "save")
	case "publish", "enable", "disable":
		return s.activate(ctx, key, cmd.Name(), o.revision)
	}
	return fmt.Errorf("unknown bpm command %q", cmd.Name())
}

func (s *bpmSession) list(ctx context.Context, o *bpmOptions) error {
	if o.unbound {
		items, err := s.templates.Unbound(ctx)
		if err != nil {
			return err
		}
		return writeJSONTo(s.out, struct {
			bpmTarget
			Items []api.BPMEntity `json:"items"`
		}{s.bpmTarget, items})
	}
	page, err := s.templates.List(ctx, o.keyword, o.page, o.size)
	if err != nil {
		return err
	}
	var hint string
	if len(page.Items) == 0 && page.Total == 0 {
		if o.keyword != "" {
			hint = "未匹配到可见流程。请去掉 --keyword 查询一次，核对应用和表单"
		} else {
			hint = "当前账号没有可见流程。请核对应用、表单可见范围和查看流程权限（workflow.bpm.read）。已知流程标识时用 bpm get <bpmKey> 核实"
		}
	}
	return writeJSONTo(s.out, struct {
		bpmTarget
		*api.BPMPage
		Hint string `json:"hint,omitempty"`
	}{s.bpmTarget, page, hint})
}

func bpmPublished(v *api.BPMVersion) bool {
	return v != nil && (v.Status == "DEPLOYED" || v.Status == "RETIRED")
}

// 与 Console 查看页一致。关闭的流程仍优先展示已发布版，不能暴露待发布的改动。
func bpmView(d *api.BPMDetail) (*api.BPMVersion, string) {
	if bpmPublished(d.Current) {
		return d.Current, "current"
	}
	var latest *api.BPMVersion
	for i := range d.History {
		v := &d.History[i]
		if bpmPublished(v) && (latest == nil || v.VersionNo > latest.VersionNo) {
			latest = v
		}
	}
	if latest != nil {
		return latest, "history"
	}
	return d.Draft, "draft"
}

func bpmEditBase(d *api.BPMDetail) (*api.BPMVersion, string) {
	if d.Draft != nil {
		return d.Draft, "draft"
	}
	return bpmView(d)
}

func (s *bpmSession) detail(ctx context.Context, key string, manage bool) (*api.BPMDetail, error) {
	d, err := s.templates.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	view, _ := bpmView(d)
	if manage {
		if !d.CanManage {
			return nil, fmt.Errorf("需要管理流程权限（workflow.bpm.write），请核对账号权限及 Console 版本。仅查看请用 bpm get %s，不带 --from draft 和 --out", key)
		}
		if strings.TrimSpace(d.Revision) == "" || d.DefinitionID == "" || (d.Status != "ENABLED" && d.Status != "DISABLED") {
			return nil, fmt.Errorf("缺少流程 revision、标识或状态，请核对 Console 版本后重新读取")
		}
		if d.Draft != nil && (!s.matches(key, d.Draft) || d.Draft.Definition["entityKey"] != viewEntity(view)) {
			return nil, fmt.Errorf("流程草稿与目标应用、流程或表单不匹配")
		}
	}
	if !s.matches(key, view) {
		return nil, fmt.Errorf("未找到匹配目标应用及流程的可见版本")
	}
	return d, nil
}

func viewEntity(v *api.BPMVersion) string {
	if v == nil {
		return ""
	}
	key, _ := v.Definition["entityKey"].(string)
	return key
}

func (s *bpmSession) matches(key string, v *api.BPMVersion) bool {
	return v != nil && v.VersionID != "" && v.VersionNo > 0 && v.Definition["appKey"] == s.AppKey && v.Definition["key"] == key &&
		v.Definition["type"] == "Make.BPM" && viewEntity(v) != ""
}

func (s *bpmSession) result(d *api.BPMDetail, v *api.BPMVersion, source string) map[string]any {
	key := v.Definition["key"].(string)
	route := "view"
	if d.CanManage {
		route = "designer"
	}
	return map[string]any{
		"context": s.Context, "appRole": s.Role, "appKey": s.AppKey, "bpmKey": key, "entityKey": viewEntity(v),
		"definitionId": d.DefinitionID, "name": d.Name, "status": d.Status, "canManage": d.CanManage,
		"source": source, "versionId": v.VersionID, "versionNo": v.VersionNo, "versionStatus": v.Status,
		"consoleUrl": s.server + "/apps/" + url.PathEscape(s.AppKey) + "/bpm/" + route + "/" + url.PathEscape(key),
	}
}

func (s *bpmSession) get(ctx context.Context, key string, o *bpmOptions) error {
	edit := o.from == "draft"
	d, err := s.detail(ctx, key, edit)
	if err != nil {
		return err
	}
	v, source := bpmView(d)
	if edit {
		v, source = bpmEditBase(d)
	}
	result := s.result(d, v, source)
	if d.FeishuEnabled != nil {
		result["feishuEnabled"] = *d.FeishuEnabled
	}
	if d.FeishuConnectStatus != "" {
		result["feishuConnectStatus"] = d.FeishuConnectStatus
	}
	if edit {
		result["revision"] = d.Revision
	}
	if o.diffCurrent {
		if d.Draft == nil {
			return fmt.Errorf("暂无待发布草稿，请先保存")
		}
		var before map[string]any
		if current, _ := bpmView(d); bpmPublished(current) {
			before = current.Definition
			result["currentVersionNo"] = current.VersionNo
		}
		result["changes"] = bpmChanges(before, v.Definition)
		result["statusAfterPublish"] = "ENABLED"
	}
	if o.out != "" {
		file := bpmFile{bpmTarget: s.bpmTarget, Action: "update", Key: key, Revision: d.Revision, Base: bpmBaseOf(d), Definition: v.Definition}
		if err := file.export(o.out); err != nil {
			return err
		}
		result["file"] = o.out
	} else {
		result["definition"] = v.Definition
	}
	return writeJSONTo(s.out, result)
}

func (file *bpmFile) export(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(file)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
