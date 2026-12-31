// [INPUT]: Cobra 根命令和本地 Console/Meta 服务。
// [OUTPUT]: 审批流程命令的选版、恢复提示、权限、飞书接入状态、差异及文件契约测试。
// [POS]: cmd/bpm 命令集成测试，不接触真实应用。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBPMCommands(t *testing.T) {
	bpm, _, err := rootCmd.Find([]string{"bpm"})
	if err != nil || bpm.Name() != "bpm" {
		t.Fatalf("missing makecli bpm: %v", err)
	}
	var names []string
	for _, cmd := range bpm.Commands() {
		if cmd.IsAvailableCommand() {
			names = append(names, cmd.Name())
			if cmd.Example == "" {
				t.Errorf("missing example for %s", cmd.Name())
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"disable", "enable", "get", "list", "publish", "save", "validate"}) {
		t.Fatalf("unexpected bpm commands: %v", names)
	}
}

const (
	bpmTestPrefix = `"type":"Make.BPM","appKey":"sandbox","entityKey":"orders","meta":{"version":"1.0.0"},
	"properties":{"flowNodes":[
		{"key":"start","type":"Make.BPM.Start","name":"提交"},
		{"key":"audit","type":"Make.BPM.Approval","name":"验收","actions":["approve","reject"],"fallback":{"type":"Make.BPM.Fallback.Error"},
		 "assignees":[{"type":"Make.BPM.Assignee.FixedUser","userIds":[`
	bpmTestWorkflow = `{"key":"close",` + bpmTestPrefix + `9007199254740993]}],`
	bpmTestCC       = `"ccSources":[{"type":"Make.BPM.Assignee.FixedUser","userIds":[12345]}],`
	bpmTestSuffix   = `},{"key":"end","type":"Make.BPM.End","name":"结束"}],
	"sequenceFlows":[{"from":"start","to":"audit"},{"from":"audit","to":"end"}]}}`
	bpmCurrent  = bpmTestWorkflow + `"approvalMode":"sequential"` + bpmTestSuffix
	bpmDraft    = bpmTestWorkflow + bpmTestCC + `"approvalMode":"sequential"` + bpmTestSuffix
	bpmEdited   = bpmTestWorkflow + bpmTestCC + `"approvalMode":"all"` + bpmTestSuffix
	bpmLookup   = `{"appKey":"sandbox","bpmKey":"close"}`
	bpmScope    = `"appKey":"sandbox","appRole":"beta","context":"test"`
	bpmRevision = "r1"
)

func bpmTestVersion(no int, status, definition string) string {
	return fmt.Sprintf(`{"versionId":"900719925474099%d","versionNo":%d,"status":%q,"definition":%s}`, no, no, status, definition)
}

func bpmTestDetail(status, revision, current, draft string) string {
	return fmt.Sprintf(`{"definitionId":9007199254740999,"definitionStatus":%q,"name":"结项","canManage":true,"revision":%q,"currentVersion":%s,"draftVersion":%s}`, status, revision, current, draft)
}

func bpmTestBoth() string {
	return bpmTestDetail("ENABLED", bpmRevision, bpmTestVersion(4, "DEPLOYED", bpmCurrent), bpmTestVersion(5, "SAVED", bpmDraft))
}

type bpmStep struct {
	op, body, response string
	revision           string
	httpStatus         int
}

func bpmOK(op, body, data string) bpmStep {
	return bpmStep{op: op, body: body, response: `{"code":200,"data":` + data + `}`}
}

func bpmRead(data string) bpmStep {
	return bpmOK("get", bpmLookup, data)
}

func bpmJSON(t *testing.T, raw string) any {
	t.Helper()
	var value any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		t.Errorf("decode %q: %v", raw, err)
	}
	return value
}

func bpmRun(t *testing.T, args []string, steps ...bpmStep) (string, error) {
	t.Helper()
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/make/meta/v1/app" {
			if r.Header.Get("X-Make-App-Key") != "project" {
				t.Error("wrong lookup key")
			}
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"project","meta":{"appRole":"prod","pairAppKey":"sandbox"}}}`)
			return
		}
		if calls >= len(steps) {
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := steps[calls]
		calls++
		if r.Method != "POST" || r.URL.RequestURI() != "/api/make/console/v1/bpm/templates/"+step.op || r.Header.Get("X-Make-App-Key") != "sandbox" || r.Header.Get("X-Make-Bpm-Revision") != step.revision {
			t.Errorf("request %d: got %s %s (revision %q), want %s (%q)", calls, r.Method, r.URL, r.Header.Get("X-Make-Bpm-Revision"), step.op, step.revision)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if step.body != "" && !reflect.DeepEqual(bpmJSON(t, string(raw)), bpmJSON(t, step.body)) {
			t.Errorf("request %s: got %s, want %s", step.op, raw, step.body)
		}
		if step.httpStatus != 0 {
			w.WriteHeader(step.httpStatus)
		}
		_, _ = fmt.Fprint(w, step.response)
	}))
	defer srv.Close()
	root := agentCreateTestRoot(t, srv.URL)
	root.AddCommand(newBPMCmd())
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(io.Discard)
	root.SetArgs(append([]string{"bpm", "--context", "test", "--app", "project"}, args...))
	err := root.ExecuteContext(t.Context())
	if calls != len(steps) {
		t.Errorf("got %d requests, want %d: %v", calls, len(steps), err)
	}
	return output.String(), err
}

func TestBPMList(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		step bpmStep
		want string
	}{
		{"empty", []string{"list"},
			bpmOK("list", `{"appKey":"sandbox","pageNo":1,"pageSize":20}`, `{"pageNo":1,"pageSize":20,"total":0,"items":[]}`), "bpm get"},
		{"no match", []string{"list", "--keyword", "结项"},
			bpmOK("list", `{"appKey":"sandbox","keyword":"结项","pageNo":1,"pageSize":20}`, `{"pageNo":1,"pageSize":20,"total":0,"items":[]}`), "--keyword"},
		{"partial", []string{"list"},
			bpmOK("list", `{"appKey":"sandbox","pageNo":1,"pageSize":20}`, `{"pageNo":1,"pageSize":20,"items":[{"bpmKey":"close"}]}`), "close"},
		{"templates", []string{"list", "--page", "2", "--size", "1", "--keyword", "结项"},
			bpmOK("list", `{"appKey":"sandbox","keyword":"结项","pageNo":2,"pageSize":1}`, `{"pageNo":2,"pageSize":1,"total":2,"items":[{"definitionId":9007199254740999,"bpmKey":"close","name":"结项","entityKey":"orders","status":"DISABLED"}]}`), "9007199254740999"},
		{"unbound", []string{"list", "--unbound"},
			bpmOK("unbound-entities", `{"appKey":"sandbox"}`, `[{"entityKey":"orders","entityName":"结项表"}]`), "结项表"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := bpmRun(t, tc.args, tc.step)
			if strings.Contains(out, `"hint"`) != (tc.name == "empty" || tc.name == "no match") {
				t.Fatalf("unexpected list hint: %s", out)
			}
			if err != nil || !strings.Contains(out, tc.want) || !strings.Contains(out, `"appKey": "sandbox"`) || !strings.Contains(out, `"items"`) || !strings.Contains(out, `"context": "test"`) {
				t.Fatalf("out=%s err=%v", out, err)
			}
		})
	}
}

func TestBPMViewOnlySelectedVersion(t *testing.T) {
	current := bpmTestVersion(4, "RETIRED", bpmCurrent)
	draft := bpmTestVersion(5, "SAVED", bpmDraft)
	old := bpmTestVersion(3, "RETIRED", bpmEdited)
	for _, tc := range []struct {
		name, detail string
		want         int
	}{
		{"read only", strings.Replace(bpmTestBoth(), `"canManage":true`, `"canManage":false`, 1), 4},
		{"manager defaults to current", bpmTestBoth(), 4},
		{"legacy omitted permission", `{"definitionStatus":"DISABLED","currentVersion":` + current + `,"draftVersion":` + draft + `}`, 4},
		{"highest published history", `{"historicalVersions":[` + old + `,` + current + `,` + draft + `],"draftVersion":` + draft + `}`, 4},
		{"draft only", `{"draftVersion":` + draft + `}`, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := bpmRun(t, []string{"get", "close"}, bpmRead(tc.detail))
			if err != nil || !strings.Contains(out, fmt.Sprintf(`"versionNo": %d`, tc.want)) || strings.Contains(out, `"revision"`) || strings.Count(out, `"versionId"`) != 1 || strings.Count(out, "9007199254740993") != 1 {
				t.Fatalf("wrong selected version: %s %v", out, err)
			}
		})
	}
}

func TestBPMExportAndPublicationDiff(t *testing.T) {
	file := filepath.Join(t.TempDir(), "approval.json")
	detail := strings.Replace(bpmTestBoth(), bpmDraft, bpmEdited, 1)
	out, err := bpmRun(t, []string{"get", "close", "--from", "draft", "--diff-current", "--out", file}, bpmRead(detail))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"action":"update",` + bpmScope + `,"bpmKey":"close","revision":"r1",` + bpmBase + `,"definition":` + bpmEdited + `}`
	if !reflect.DeepEqual(bpmJSON(t, string(raw)), bpmJSON(t, want)) {
		t.Fatalf("wrong edit file: %s", raw)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("export permissions: %v %v", info, err)
	}
	data := bpmJSON(t, out).(map[string]any)
	changes, ok := data["changes"].([]any)
	if !ok || len(changes) != 2 || !strings.Contains(out, "ccSources") || !strings.Contains(out, "sequential") || data["revision"] != "r1" || data["versionNo"] != json.Number("5") {
		t.Fatalf("must show all pending changes: %s", out)
	}
	if _, err = bpmRun(t, []string{"get", "close", "--from", "draft", "--out", file}, bpmRead(bpmTestBoth())); err == nil {
		t.Fatal("overwrote local edits")
	}
}

func TestBPMReadGuards(t *testing.T) {
	for _, detail := range []string{
		strings.Replace(bpmTestBoth(), `"canManage":true`, `"canManage":false`, 1),
		strings.Replace(bpmTestBoth(), `"canManage":true,`, "", 1),
		strings.Replace(bpmTestBoth(), `"revision":"r1",`, "", 1),
		strings.ReplaceAll(bpmTestBoth(), "sandbox", "other"),
		strings.ReplaceAll(bpmTestBoth(), `"key":"close"`, `"key":"other"`),
	} {
		file := filepath.Join(t.TempDir(), "x.json")
		out, err := bpmRun(t, []string{"get", "close", "--from", "draft", "--out", file}, bpmRead(detail))
		if err == nil || out != "" {
			t.Fatalf("unexpected access: %s %v", out, err)
		}
		if _, err = os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("unexpected file")
		}
	}
	for _, args := range [][]string{{"get", "close", "--from", "history"}, {"get", "close", "--diff-current"}, {"get", "close", "--out", "other.json"}, {"list", "--size", "101"}, {"list", "--unbound", "--keyword", "foo"}, {"list", "--appRole", "all"}, {"list", "--output", "table"}} {
		if _, err := bpmRun(t, args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestBPMEditBaseWithoutDraft(t *testing.T) {
	detail := bpmTestDetail("ENABLED", "r1", bpmTestVersion(4, "DEPLOYED", bpmCurrent), "null")
	out, err := bpmRun(t, []string{"get", "close", "--from", "draft"}, bpmRead(detail))
	if err != nil || !strings.Contains(out, `"source": "current"`) {
		t.Fatalf("out=%s err=%v", out, err)
	}
	if _, err = bpmRun(t, []string{"get", "close", "--from", "draft", "--diff-current"}, bpmRead(detail)); err == nil {
		t.Fatal("reviewed a nonexistent draft")
	}
}

func TestBPMChanges(t *testing.T) {
	before := bpmJSON(t, `{"properties":{"flowNodes":[{"key":"audit","people":{"userIds":["9007199254740993"]},"visible":false},{"key":"done"}],"sequenceFlows":[{"from":"audit","to":"done"}]}}`).(map[string]any)
	after := bpmJSON(t, `{"properties":{"flowNodes":[{"key":"new"},{"key":"audit","people":{"userIds":[9007199254740993]}},{"key":"done"}],"sequenceFlows":[{"from":"new","to":"done"}]}}`).(map[string]any)
	changes := bpmChanges(before, after)
	raw, err := json.Marshal(changes)
	if err != nil || len(changes) != 3 || bytes.Contains(raw, []byte("userIds")) || !bytes.Contains(raw, []byte("visible")) || !bytes.Contains(raw, []byte("new")) || !bytes.Contains(raw, []byte("from")) {
		t.Fatalf("unexpected changes: %s %v", raw, err)
	}
	reordered := bpmJSON(t, `{"properties":{"flowNodes":[{"key":"done"},{"key":"audit","people":{"userIds":["9007199254740993"]},"visible":false}],"sequenceFlows":[{"from":"audit","to":"done"}]}}`).(map[string]any)
	if len(bpmChanges(before, reordered)) == 0 {
		t.Fatal("lost node order")
	}
	if len(bpmChanges(before, before)) != 0 {
		t.Fatal("unchanged definition reported as changed")
	}
	if len(bpmChanges(nil, before)) == 0 {
		t.Fatal("creation not shown")
	}
}

func TestBPMFeishuConnectionIsReadOnlyMetadata(t *testing.T) {
	const flags = `"feishuEnabled":false,"feishuConnectStatus":"NOT_CONNECTED","appSecretName":"secretRef","feishuConnectErrorMessage":"internal"`
	page := `{"pageNo":1,"pageSize":20,"total":1,"items":[{"bpmKey":"close",` + flags + `}]}`
	list, err := bpmRun(t, []string{"list"}, bpmOK("list", `{"appKey":"sandbox","pageNo":1,"pageSize":20}`, page))
	if err != nil || !strings.Contains(list, `"feishuEnabled": false`) || !strings.Contains(list, `"feishuConnectStatus": "NOT_CONNECTED"`) || strings.Contains(list, "secretRef") || strings.Contains(list, "internal") {
		t.Fatalf("list did not preserve safe connection state: %s %v", list, err)
	}
	file := filepath.Join(t.TempDir(), "draft.json")
	detail := `{"feishuEnabled":true,"feishuConnectStatus":"CONNECTED","appSecretName":"secretRef",` + bpmTestBoth()[1:]
	out, err := bpmRun(t, []string{"get", "close", "--from", "draft", "--out", file}, bpmRead(detail))
	if err != nil || !strings.Contains(out, `"feishuEnabled": true`) || !strings.Contains(out, `"feishuConnectStatus": "CONNECTED"`) || strings.Contains(out, "secretRef") {
		t.Fatalf("unexpected detail: %s %v", out, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil || bytes.Contains(raw, []byte("feishu")) {
		t.Fatalf("connection state leaked into editable file: %v", err)
	}
	old, err := bpmRun(t, []string{"get", "close"}, bpmRead(bpmTestBoth()))
	if err != nil || strings.Contains(old, "feishu") {
		t.Fatalf("missing metadata treated as known: %s %v", old, err)
	}
}

func TestBPMViewerHint(t *testing.T) {
	view := strings.Replace(bpmTestBoth(), `"canManage":true`, `"canManage":false`, 1)
	out, err := bpmRun(t, []string{"get", "close", "--from", "draft"}, bpmRead(view))
	if err == nil || out != "" || !strings.Contains(err.Error(), "workflow.bpm.write") || !strings.Contains(err.Error(), "bpm get close") {
		t.Fatalf("viewer: %s %v", out, err)
	}
}
