package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutomationWrites(t *testing.T) {
	for _, tc := range []struct {
		name, op, status         string
		invalid, confirm, writes bool
	}{
		{"create disabled", "create", "", false, false, true}, {"invalid rule", "create", "", true, false, false}, {"active change needs consent", "update", "enabled", false, false, false}, {"active edit preserves status", "update", "enabled", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes int
			var targetApp = "sales"
			var saved map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b map[string]any
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Error(err)
				}
				var data any
				switch r.URL.Path {
				case "/api/make/meta/v1/app":
					data = map[string]any{"key": targetApp, "name": "Sales", "type": "Make.App"}
				case "/api/make/meta/automation/validate":
					data = map[string]any{"valid": !tc.invalid, "diagnostics": []any{}}
				case "/api/make/meta/v1/automation":
					if b["appKey"] != targetApp {
						t.Errorf("wrong app %v", b["appKey"])
					}
					switch r.Header.Get("X-Make-Target") {
					case "MakeService.GetResource":
						if saved != nil {
							data = saved
						} else {
							data = map[string]any{"key": "orders", "type": "Make.Automation", "appKey": targetApp, "status": tc.status, "name": "before", "properties": map[string]any{}}
						}
					case "MakeService.CreateResource", "MakeService.UpdateResource":
						writes++
						want := tc.status
						if want == "" {
							want = "disabled"
						}
						if b["status"] != want {
							t.Errorf("status %v", b["status"])
						}
						saved = b
						data = b
					default:
						t.Errorf("unexpected target")
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				if err := json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": data}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			root := agentCreateTestRoot(t, server.URL)
			root.AddCommand(newAutomationCmd())
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			f := filepath.Join(t.TempDir(), "order.yaml")
			if err := os.WriteFile(f, []byte("key: orders\ntype: Make.Automation\nname: changed\nproperties: {}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"automation", tc.op}
			if tc.op == "update" {
				args = append(args, "orders")
			}
			args = append(args, "--app", targetApp, "--appRole", "prod", "-f", f, "--access-token", "example")
			if tc.confirm {
				args = append(args, "--confirm")
			}
			root.SetArgs(args)
			err := root.Execute()
			if (err == nil) != tc.writes || (writes != 0) != tc.writes {
				t.Fatalf("err=%v writes=%d output=%s", err, writes, out.String())
			}
			if tc.invalid && !strings.Contains(out.String(), "diagnostics") {
				t.Error("lost validation diagnostics")
			}
		})
	}
}

func TestAutomationRejectsScopeMismatchBeforeWrite(t *testing.T) {
	for _, tc := range []struct {
		name, fileFields string
		args             []string
	}{
		{"different app", "appKey: another", []string{"create"}},
		{"different rule", "", []string{"update", "different"}},
		{"implicit activation", "status: enabled", []string{"create"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/make/meta/v1/app" {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				_, _ = w.Write([]byte(`{"code":200,"data":{"key":"sales"}}`))
			}))
			defer srv.Close()
			root := agentCreateTestRoot(t, srv.URL)
			root.AddCommand(newAutomationCmd())
			f := filepath.Join(t.TempDir(), "orders.yaml")
			if err := os.WriteFile(f, []byte("type: Make.Automation\nkey: orders\nproperties: {}\n"+tc.fileFields), 0600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"automation"}, tc.args...)
			root.SetArgs(append(args, "--app", "sales", "--appRole", "prod", "-f", f))
			if err := root.Execute(); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestAutomationDiffDoesNotDiscloseValues(t *testing.T) {
	before := map[string]any{"steps": []any{map[string]any{"body": map[string]any{"old": "private-value"}}}}
	after := map[string]any{"steps": []any{map[string]any{"body": map[string]any{"new": "another-private-value"}}}}
	var paths []string
	automationDiff("", before, after, &paths)
	got := strings.Join(paths, " ")
	if len(paths) != 2 || !strings.Contains(got, "steps[0].body.old") || !strings.Contains(got, "steps[0].body.new") {
		t.Errorf("unexpected change paths: %s", got)
	}
}

func TestAutomationUpdateVerifiesReadback(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		ok           bool
	}{
		{"server defaults", `"name":"new","meta":{"appID":"9"},"properties":{"trigger":{"type":"Make.Trigger.Schedule","properties":{"timezone":"Asia/Shanghai","cron":"0 8 * * *"}}}`, true},
		{"stale name", `"name":"old","properties":{"trigger":{"type":"Make.Trigger.Schedule","properties":{"cron":"0 8 * * *"}}}`, false},
		{"stale nested field", `"name":"new","properties":{"trigger":{"type":"Make.Trigger.Schedule","properties":{"cron":"0 7 * * *"}}}`, false},
		{"retained removed field", `"name":"new","properties":{"description":"private-old","trigger":{"type":"Make.Trigger.Schedule","properties":{"cron":"0 8 * * *"}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/make/meta/v1/app":
					_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"sales"}}`)
				case strings.HasSuffix(r.URL.Path, "/validate"):
					_, _ = fmt.Fprint(w, `{"code":200,"data":{"valid":true}}`)
				case r.Header.Get("X-Make-Target") == "MakeService.UpdateResource":
					writes++
					_, _ = fmt.Fprint(w, `{"code":200}`)
				default:
					fields := tc.result
					if writes == 0 {
						fields = `"name":"old","meta":{"appID":"9"},"properties":{"description":"private-old","trigger":{"type":"Make.Trigger.Schedule","properties":{"cron":"0 7 * * *","timezone":"Asia/Shanghai"}}}`
					}
					_, _ = fmt.Fprintf(w, `{"code":200,"data":{"appKey":"sales","key":"orders","status":"disabled",%s}}`, fields)
				}
			}))
			defer srv.Close()
			file := filepath.Join(t.TempDir(), "orders.json")
			if err := os.WriteFile(file, []byte(`{"type":"Make.Automation","key":"orders","name":"new","properties":{"trigger":{"type":"Make.Trigger.Schedule","properties":{"cron":"0 8 * * *"}}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			root := agentCreateTestRoot(t, srv.URL)
			root.AddCommand(newAutomationCmd())
			root.SetArgs([]string{"automation", "update", "orders", "--app", "sales", "--appRole", "prod", "-f", file})
			err := root.Execute()
			if writes != 1 || (err == nil) != tc.ok || (err != nil && (!strings.Contains(err.Error(), "not confirmed") || strings.Contains(err.Error(), "private-old"))) {
				t.Fatalf("writes=%d, err=%v", writes, err)
			}
		})
	}
}

func TestAutomationReadbackMatchesOrderedSteps(t *testing.T) {
	steps := func(keys ...string) map[string]any {
		list := make([]any, len(keys))
		for i, key := range keys {
			list[i] = map[string]any{"key": key}
		}
		return map[string]any{"properties": map[string]any{"steps": list}}
	}
	want := steps("check", "notify")
	for _, got := range []map[string]any{steps("notify", "check"), steps("check"), steps("check", "notify", "extra")} {
		if automationDefinitionConfirmed(nil, want, got) {
			t.Fatal("confirmed a different step sequence")
		}
	}
	if !automationDefinitionConfirmed(nil, want, steps("check", "notify")) {
		t.Fatal("expected matching step sequence")
	}
}
