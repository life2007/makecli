// [INPUT]: 带版本的审批 JSON 文件、本地模拟 Console 的读写序列。
// [OUTPUT]: 草稿保存、发布确认、启停隔离、校验提示、网关异常恢复与回读断言。
// [POS]: cmd/bpm 写命令端到端协议测试。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	bpmBase          = `"base":{"definitionId":"9007199254740999","status":"ENABLED","currentVersionId":"9007199254740994","draftVersionId":"9007199254740995","draftVersionNo":5}`
	bpmUpdateFile    = `{"action":"update",` + bpmScope + `,"bpmKey":"close","revision":"r1",` + bpmBase + `,"definition":` + bpmEdited + `}`
	bpmNewDefinition = `{` + bpmTestPrefix + `"9007199254740993"]}],` + bpmTestCC + `"approvalMode":"all"` + bpmTestSuffix
	bpmNewFile       = `{"action":"create",` + bpmScope + `,"name":"结项","definition":` + bpmNewDefinition + `}`
	bpmCreateBody    = `{"appKey":"sandbox","name":"结项","definition":` + bpmNewDefinition + `}`
	bpmValid         = `{"valid":true,"diagnostics":[]}`
	bpmInvalid       = `{"valid":false,"diagnostics":[{"path":"$.properties.flowNodes[1].approvalMode","code":"INVALID_MODE","message":"unsupported approval mode"}]}`
)

func bpmInput(t *testing.T, contents string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "approval.json")
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func bpmUpdateChecks() []bpmStep {
	return []bpmStep{bpmRead(bpmTestBoth()), bpmOK("validate", bpmEdited, bpmValid)}
}

func bpmCreateChecks() []bpmStep {
	preview := strings.Replace(bpmNewDefinition, "{", `{"key":"bpm_preview",`, 1)
	return []bpmStep{
		bpmOK("name/check", `{"appKey":"sandbox","name":"结项"}`, "true"),
		bpmOK("unbound-entities", `{"appKey":"sandbox"}`, `[{"entityKey":"orders","entityName":"结项表"}]`),
		bpmOK("validate", preview, bpmValid),
	}
}

func bpmPost(op, body string) bpmStep {
	step := bpmOK(op, body, body)
	step.revision = bpmRevision
	return step
}

func bpmAfterSave() string {
	return bpmTestDetail("ENABLED", "r2", bpmTestVersion(4, "DEPLOYED", bpmCurrent), bpmTestVersion(5, "SAVED", bpmEdited))
}

func bpmAfterCreate() string {
	return bpmTestDetail("DISABLED", "r2", "null", bpmTestVersion(1, "SAVED", bpmEdited))
}

func TestBPMValidation(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		steps       []bpmStep
	}{
		{"update", bpmUpdateFile, bpmUpdateChecks()},
		{"create", bpmNewFile, bpmCreateChecks()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := bpmRun(t, []string{"validate", "-f", bpmInput(t, tc.input), "--diff"}, tc.steps...)
			if err != nil {
				t.Fatal(err)
			}
			result := bpmJSON(t, out).(map[string]any)
			changes, ok := result["changes"].([]any)
			if !ok || len(changes) != 1 || result["valid"] != true || strings.Contains(out, "bpm_preview") {
				t.Fatalf("wrong preview: %s", out)
			}
			if tc.name == "update" && (!strings.Contains(out, "approvalMode") || strings.Contains(out, "ccSources")) {
				t.Fatalf("preview must only show this edit: %s", out)
			}
		})
	}
}

func TestBPMValidationGuards(t *testing.T) {
	for _, op := range []string{"validate", "save"} {
		for _, invalid := range []string{bpmInvalid, `{"diagnostics":[]}`} {
			out, err := bpmRun(t, []string{op, "-f", bpmInput(t, bpmUpdateFile)}, bpmRead(bpmTestBoth()), bpmOK("validate", bpmEdited, invalid))
			if err == nil || (invalid == bpmInvalid && (!strings.Contains(err.Error(), "bpm validate") ||
				!strings.Contains(out, "INVALID_MODE") || !strings.Contains(out, "flowNodes[1]"))) {
				t.Fatalf("invalid workflow: %s %v", out, err)
			}
		}
	}
	for _, tc := range []struct {
		name, input string
		steps       []bpmStep
	}{
		{"context", strings.Replace(bpmUpdateFile, `"test"`, `"production"`, 1), nil},
		{"app", strings.Replace(bpmUpdateFile, "sandbox", "other", 1), nil},
		{"role", strings.Replace(bpmUpdateFile, "beta", "prod", 1), nil},
		{"definition app", strings.Replace(bpmUpdateFile, bpmEdited, strings.Replace(bpmEdited, "sandbox", "other", 1), 1), nil},
		{"key", strings.Replace(bpmUpdateFile, "close", "other", 1), nil},
		{"entity", strings.Replace(bpmUpdateFile, "orders", "other", 1), []bpmStep{bpmRead(bpmTestBoth())}},
		{"invalid action", strings.Replace(bpmNewFile, "create", "upsert", 1), nil},
		{"name required", strings.Replace(bpmNewFile, "结项", "", 1), nil},
		{"key disallowed", strings.Replace(bpmNewFile, bpmNewDefinition, bpmEdited, 1), nil},
		{"extra property", strings.Replace(bpmNewFile, "{", `{"publish":true,`, 1), nil},
		{"trailing JSON", bpmNewFile + " {}", nil},
		{"revision", strings.Replace(bpmUpdateFile, "r1", "", 1), nil},
		{"stale", bpmUpdateFile, []bpmStep{bpmRead(strings.Replace(bpmTestBoth(), "r1", "r2", 1))}},
		{"permission", bpmUpdateFile, []bpmStep{bpmRead(strings.Replace(bpmTestBoth(), `"canManage":true`, `"canManage":false`, 1))}},
		{"name taken", bpmNewFile, []bpmStep{bpmOK("name/check", `{"appKey":"sandbox","name":"结项"}`, "false")}},
		{"bound", bpmNewFile, []bpmStep{bpmCreateChecks()[0], bpmOK("unbound-entities", `{"appKey":"sandbox"}`, "[]")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := bpmInput(t, tc.input)
			out, err := bpmRun(t, []string{"save", "-f", file}, tc.steps...)
			if err == nil {
				t.Fatal("unsafe save accepted")
			}
			if tc.name == "stale" && (!strings.Contains(out, `"conflict": true`) || !strings.Contains(err.Error(), "bpm get close --from draft --out")) {
				t.Fatalf("missing recovery hint: %s %v", out, err)
			}
			if raw, err := os.ReadFile(file); err != nil || !bytes.Equal(raw, []byte(tc.input)) {
				t.Fatal("changed local file")
			}
		})
	}
}

func TestBPMCreateCompleteDraft(t *testing.T) {
	create := bpmOK("create", bpmCreateBody, `{"bpmKey":"close","status":"DISABLED"}`)
	steps := append(bpmCreateChecks(), create, bpmRead(bpmAfterCreate()))
	out, err := bpmRun(t, []string{"save", "-f", bpmInput(t, bpmNewFile)}, steps...)
	if err != nil || !strings.Contains(out, `"verified": true`) || !strings.Contains(out, `"versionNo": 1`) || !strings.Contains(out, "/apps/sandbox/bpm/designer/close") || !strings.Contains(out, "DISABLED") {
		t.Fatalf("missing verified draft: %s %v", out, err)
	}
	create.response = `{"code":409,"msg":"already bound"}`
	out, err = bpmRun(t, []string{"save", "-f", bpmInput(t, bpmNewFile)}, append(bpmCreateChecks(), create)...)
	if err == nil || !strings.Contains(err.Error(), "already bound") {
		t.Fatalf("conflict: %s %v", out, err)
	}
}

func TestBPMCreateTimeout(t *testing.T) {
	timeout := bpmStep{op: "create", body: bpmCreateBody, httpStatus: 504, response: `{"code":504}`}
	for _, tc := range []struct {
		name, entities, detail string
		ok                     bool
	}{
		{"recovered", `[{"entityKey":"orders","bpmKey":"close"}]`, bpmAfterCreate(), true},
		{"wrong contents", `[{"entityKey":"orders","bpmKey":"close"}]`, strings.Replace(bpmAfterCreate(), bpmEdited, bpmDraft, 1), false},
		{"different name", `[{"entityKey":"orders","bpmKey":"close"}]`, strings.Replace(bpmAfterCreate(), "结项", "其他", 1), false},
		{"unknown", "[]", "", false},
		{"ambiguous", `[{"entityKey":"orders","bpmKey":"close"},{"entityKey":"orders","bpmKey":"other"}]`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := append(bpmCreateChecks(), timeout,
				bpmOK("list", `{"appKey":"sandbox","pageNo":1,"pageSize":100}`, `{"pageNo":1,"pageSize":1,"total":2,"items":[{"entityKey":"other","name":"结项","bpmKey":"skip"}]}`),
				bpmOK("list", `{"appKey":"sandbox","pageNo":2,"pageSize":100}`, `{"pageNo":2,"pageSize":1,"total":2,"items":`+tc.entities+`}`),
			)
			if tc.detail != "" {
				steps = append(steps, bpmRead(tc.detail))
			}
			out, err := bpmRun(t, []string{"save", "-f", bpmInput(t, bpmNewFile)}, steps...)
			if (err == nil) != tc.ok || (tc.ok && !strings.Contains(out, `"recovered": true`)) || (!tc.ok && !strings.Contains(err.Error(), "结果未知")) {
				t.Fatalf("unexpected outcome: %s %v", out, err)
			}
		})
	}
}

func TestBPMSaveVerification(t *testing.T) {
	for _, tc := range []struct {
		name, detail string
		timeout, ok  bool
	}{
		{"saved", bpmAfterSave(), false, true},
		{"confirmed despite timeout", bpmAfterSave(), true, true},
		{"old after timeout", bpmTestBoth(), true, false},
		{"wrong draft", bpmTestBoth(), false, false},
		{"missing draft", bpmTestDetail("ENABLED", "r2", bpmTestVersion(4, "DEPLOYED", bpmCurrent), "null"), false, false},
		{"new definition", strings.Replace(bpmAfterSave(), "9007199254740999", "9007199254740990", 1), false, false},
		{"wrong version", strings.Replace(bpmAfterSave(), "9007199254740995", "9007199254740996", 1), false, false},
		{"wrong status", strings.Replace(bpmAfterSave(), "ENABLED", "DISABLED", 1), false, false},
		{"published changed", strings.Replace(bpmAfterSave(), bpmCurrent, bpmDraft, 1), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			save := bpmPost("draft/save", bpmEdited)
			if tc.timeout {
				save.httpStatus = 504
			}
			steps := append(bpmUpdateChecks(), save, bpmRead(tc.detail))
			out, err := bpmRun(t, []string{"save", "-f", bpmInput(t, bpmUpdateFile)}, steps...)
			if (err == nil) != tc.ok || strings.Contains(out, `"verified": true`) != tc.ok {
				t.Fatalf("wrong readback: %s %v", out, err)
			}
			if !tc.ok {
				want := "已保存，待核对"
				if tc.timeout {
					want = "结果未知"
				}
				if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "bpm get close --from draft") {
					t.Fatal(err)
				}
				if tc.name == "wrong draft" && (!strings.Contains(out, "approvalMode") || !strings.Contains(out, "changes")) {
					t.Fatalf("lost difference: %s", out)
				}
			}
		})
	}
}

func TestBPMNoBlindSaveRetry(t *testing.T) {
	save := bpmPost("draft/save", bpmEdited)
	conflict := save
	conflict.response = `{"code":409,"msg":"revision conflict"}`
	file := bpmInput(t, bpmUpdateFile)
	if _, err := bpmRun(t, []string{"save", "-f", file}, append(bpmUpdateChecks(), conflict)...); err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("missing conflict: %v", err)
	}
	steps := append(bpmUpdateChecks(), save, bpmStep{op: "get", body: bpmLookup, response: `{"code":500}`})
	if _, err := bpmRun(t, []string{"save", "-f", file}, steps...); err == nil || !strings.Contains(err.Error(), "已保存，待核对") {
		t.Fatalf("missing verification: %v", err)
	}
	for _, tc := range []struct {
		detail string
		ok     bool
	}{
		{bpmAfterSave(), true},
		{strings.Replace(bpmAfterSave(), "ENABLED", "DISABLED", 1), false},
		{strings.Replace(bpmAfterSave(), "9007199254740995", "9007199254740996", 1), false},
		{bpmTestDetail("ENABLED", "r2", bpmTestVersion(5, "DEPLOYED", bpmEdited), "null"), false},
	} {
		out, err := bpmRun(t, []string{"save", "-f", file}, bpmRead(tc.detail))
		if (err == nil) != tc.ok || strings.Contains(out, `"unchanged": true`) != tc.ok {
			t.Fatalf("repeat submit: %s %v", out, err)
		}
	}
}

func TestBPMConfirmedPublication(t *testing.T) {
	args := []string{"publish", "close", "--revision", bpmRevision, "--confirm"}
	publish := bpmPost("publish", bpmDraft)
	previous := bpmTestDetail("DISABLED", "r1", bpmTestVersion(4, "RETIRED", bpmCurrent), bpmTestVersion(5, "SAVED", bpmDraft))
	current := bpmTestDetail("ENABLED", "r2", bpmTestVersion(5, "DEPLOYED", bpmDraft), "null")
	for _, tc := range []struct {
		name, detail string
		timeout, ok  bool
	}{
		{"publish also enables", current, false, true},
		{"confirmed despite timeout", current, true, true},
		{"still on V4", previous, false, false},
		{"wrong version", strings.Replace(current, "9007199254740995", "9007199254740994", 1), false, false},
		{"content edited", strings.Replace(current, bpmDraft, bpmEdited, 1), false, false},
		{"still disabled", strings.Replace(current, "ENABLED", "DISABLED", 1), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			post := publish
			if tc.timeout {
				post.httpStatus = 504
			}
			out, err := bpmRun(t, args, bpmRead(previous), post, bpmRead(tc.detail))
			if (err == nil) != tc.ok || strings.Contains(out, `"verified": true`) != tc.ok {
				t.Fatalf("publication: %s %v", out, err)
			}
			if tc.ok && !strings.Contains(out, `"status": "ENABLED"`) {
				t.Fatalf("missing live version: %s", out)
			}
		})
	}
	for _, incomplete := range [][]string{args[:2], args[:4], {"publish", "close", "--confirm"}, {"publish", "close", "--revision", "", "--confirm"}} {
		if _, err := bpmRun(t, incomplete); err == nil {
			t.Fatalf("published without review: %v", incomplete)
		}
	}
	for _, detail := range []string{
		current,
		strings.Replace(previous, "r1", "r2", 1),
		strings.Replace(previous, "SAVED", "PUBLISHING", 1),
		strings.Replace(previous, `"canManage":true`, `"canManage":false`, 1),
	} {
		if _, err := bpmRun(t, args, bpmRead(detail)); err == nil {
			t.Fatal("accepted unreviewed draft")
		}
	}
}

func TestBPMStatusKeepsBothVersions(t *testing.T) {
	disabled := bpmTestDetail("DISABLED", "r2", bpmTestVersion(4, "RETIRED", bpmCurrent), bpmTestVersion(5, "SAVED", bpmDraft))
	for _, tc := range []struct{ op, status, before, after string }{
		{"enable", "ENABLED", disabled, bpmTestBoth()},
		{"disable", "DISABLED", bpmTestBoth(), disabled},
	} {
		t.Run(tc.op, func(t *testing.T) {
			args := []string{tc.op, "close"}
			status := bpmOK("status", fmt.Sprintf(`{"appKey":"sandbox","bpmKey":"close","status":%q}`, tc.status), "null")
			out, err := bpmRun(t, args, bpmRead(tc.before), status, bpmRead(tc.after))
			if err != nil {
				t.Fatal(err)
			}
			result := bpmJSON(t, out).(map[string]any)
			if result["status"] != tc.status || result["versionNo"] != json.Number("4") || result["verified"] != true {
				t.Fatalf("unexpected status: %s", out)
			}
			for _, mismatch := range []string{tc.before, strings.Replace(tc.after, bpmDraft, bpmEdited, 1), strings.Replace(tc.after, bpmCurrent, bpmEdited, 1)} {
				if _, err := bpmRun(t, args, bpmRead(tc.before), status, bpmRead(mismatch)); err == nil {
					t.Fatal("missed status drift")
				}
			}
			if _, err := bpmRun(t, args, bpmRead(bpmAfterCreate())); err == nil || !strings.Contains(err.Error(), "请先发布") {
				t.Fatalf("no published version: %v", err)
			}
		})
	}
}

func TestBPMFirstEditAndRepeat(t *testing.T) {
	before := bpmTestDetail("ENABLED", "r1", bpmTestVersion(4, "DEPLOYED", bpmCurrent), "null")
	base := `"base":{"definitionId":"9007199254740999","status":"ENABLED","currentVersionId":"9007199254740994"}`
	file := bpmInput(t, strings.Replace(bpmUpdateFile, bpmBase, base, 1))
	args := []string{"save", "-f", file}
	_, err := bpmRun(t, args, bpmRead(before), bpmOK("validate", bpmEdited, bpmValid), bpmPost("draft/save", bpmEdited), bpmRead(bpmAfterSave()))
	if err != nil {
		t.Fatal(err)
	}
	out, err := bpmRun(t, args, bpmRead(bpmAfterSave()))
	if err != nil || !strings.Contains(out, `"unchanged": true`) {
		t.Errorf("second submit of first edit %s %v", out, err)
	}
	withoutChanges := bpmInput(t, strings.Replace(strings.Replace(bpmUpdateFile, bpmBase, base, 1), bpmEdited, bpmCurrent, 1))
	out, err = bpmRun(t, []string{"save", "-f", withoutChanges}, bpmRead(before), bpmOK("validate", bpmCurrent, bpmValid))
	if err != nil || !strings.Contains(out, `"source": "current"`) || !strings.Contains(out, `"unchanged": true`) {
		t.Fatalf("must not claim a draft was created for unchanged current: %s %v", out, err)
	}
}

func TestBPMPublishRefusesChangedReadback(t *testing.T) {
	detail := bpmTestBoth()
	bad := strings.Replace(detail, bpmDraft, strings.Replace(bpmDraft, "orders", "unrelated", 1), 1)
	args := []string{"publish", "close", "--confirm", "--revision", "r1"}
	if _, err := bpmRun(t, args, bpmRead(bad)); err == nil {
		t.Fatal("published a different form")
	}
	rejected := bpmPost("publish", bpmDraft)
	rejected.response = `{"code":400001,"msg":"revision changed"}`
	if _, err := bpmRun(t, args, bpmRead(detail), rejected); err == nil || !strings.Contains(err.Error(), "revision changed") {
		t.Fatalf("missing publication conflict: %v", err)
	}
}

func TestBPMStatusTimeoutAndPermissions(t *testing.T) {
	args := []string{"disable", "close"}
	denied := strings.Replace(bpmTestBoth(), `"canManage":true`, `"canManage":false`, 1)
	if _, err := bpmRun(t, args, bpmRead(denied)); err == nil {
		t.Fatal("read-only status change")
	}
	status := bpmOK("status", `{"appKey":"sandbox","bpmKey":"close","status":"DISABLED"}`, "null")
	status.httpStatus = 504
	if _, err := bpmRun(t, args, bpmRead(bpmTestBoth()), status, bpmRead(bpmTestBoth())); err == nil || !strings.Contains(err.Error(), "结果未知") {
		t.Fatalf("unverified timeout: %v", err)
	}
}

func TestBPMSaveWrappedUnavailable(t *testing.T) {
	save := bpmPost("draft/save", bpmEdited)
	save.response = `{"code":503,"msg":"service unavailable"}`
	for _, saved := range []bool{true, false} {
		detail := bpmTestBoth()
		if saved {
			detail = bpmAfterSave()
		}
		steps := append(bpmUpdateChecks(), save, bpmRead(detail))
		out, err := bpmRun(t, []string{"save", "-f", bpmInput(t, bpmUpdateFile)}, steps...)
		if saved && (err != nil || !strings.Contains(out, `"recovered": true`)) {
			t.Fatalf("lost confirmed write: %s %v", out, err)
		}
		if !saved && (err == nil || !strings.Contains(err.Error(), "结果未知") || !strings.Contains(err.Error(), "503") ||
			!strings.Contains(err.Error(), "bpm get close --from draft") || !strings.Contains(err.Error(), "勿重复提交")) {
			t.Fatalf("missing uncertain write: %s %v", out, err)
		}
	}
}
