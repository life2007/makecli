// [INPUT]: 本地 Meta 与 Console 回执、已配置的 API 客户端。
// [OUTPUT]: BPM 应用配对、请求隔离、业务错误及不确定结果的契约测试。
// [POS]: internal/api/bpm.go 的协议边界。
// [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const bpmPath = "/console/v1/bpm/templates/"

func TestBPMTarget(t *testing.T) {
	for _, tc := range []struct{ key, role, metadata, want string }{
		{"project", "beta", `{"key":"project","meta":{"appRole":"prod","pairAppKey":"sandbox"}}`, "sandbox"},
		{"project", "prod", `{"key":"project"}`, "project"},
		{"sandbox", "prod", `{"key":"sandbox","meta":{"appRole":"beta","pairAppKey":"project"}}`, "project"},
		{"sandbox", "beta", `{"key":"sandbox","meta":{"appRole":"beta","pairAppKey":"project"}}`, "sandbox"},
		{"project", "prod", `{"key":"other"}`, ""},
		{"project", "beta", `{"key":"project"}`, ""},
		{"project", "beta", `{"key":"project","meta":{"pairAppKey":"project"}}`, ""},
		{"project", "qa", `{"key":"project"}`, ""},
	} {
		t.Run(tc.key+"-"+tc.role, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.RequestURI() != "/meta/v1/app" || r.Header.Get("X-Make-Target") != "MakeService.GetResource" || r.Header.Get("X-Make-App-Key") != tc.key {
					t.Errorf("wrong Meta request: %s", r.URL)
				}
				_, _ = fmt.Fprintf(w, `{"code":200,"data":%s}`, tc.metadata)
			}))
			defer srv.Close()
			bpm, err := New(srv.URL, "test").BPMTemplates(t.Context(), tc.key, tc.role)
			if (err != nil) != (tc.want == "") || (err == nil && bpm.AppKey() != tc.want) {
				t.Fatalf("want app %q, got %+v err=%v", tc.want, bpm, err)
			}
		})
	}
}

func TestBPMScopedRequests(t *testing.T) {
	var debug bytes.Buffer
	headers := map[string]string{"X-Tenant-ID": "77"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/meta/v1/app" {
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"project"}}`)
			return
		}
		if r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer test-token" ||
			r.Header.Get("X-Make-Source") != "cli" || r.Header.Get("X-Make-App-Key") != "project" ||
			r.Header.Get("X-Make-Target") != "" || r.Header.Get("X-Log-Id") == "" || r.Header.Get("Traceparent") == "" || r.Header.Get("X-Tenant-ID") != "77" {
			t.Errorf("wrong headers or target for %s", r.URL)
		}
		wantRevision := ""
		switch r.URL.Path {
		case bpmPath + "draft/save", bpmPath + "publish":
			wantRevision = "revision-1"
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"close","appKey":"project"}}`)
		case bpmPath + "validate":
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"valid":true,"diagnostics":[]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
		if got := r.Header.Get("X-Make-Bpm-Revision"); got != wantRevision {
			t.Errorf("unexpected revision %q on %s", got, r.URL)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "test-token", WithHeaders(headers), WithDebug(true, DebugJSON))
	c.debug.w = &debug
	bpm, err := c.BPMTemplates(t.Context(), "project", "prod")
	if err != nil {
		t.Fatal(err)
	}
	def := map[string]any{"key": "close", "appKey": "project", "private": "confidential-name"}
	if err := bpm.Save(t.Context(), def, "revision-1"); err != nil {
		t.Fatal(err)
	}
	if err := bpm.Publish(t.Context(), def, "revision-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := bpm.Validate(t.Context(), def); err != nil {
		t.Fatal(err)
	}
	if len(headers) != 1 || strings.Contains(debug.String(), "confidential-name") || strings.Contains(debug.String(), "test-token") {
		t.Fatal("scope leaked into other requests or debug")
	}
	if err := bpm.Publish(t.Context(), def, ""); err == nil {
		t.Fatal("publication without revision")
	}
}

func TestBPMErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		response      string
		unknown, auth bool
	}{
		{"HTTP failure", 403, `{"code":200,"data":{"valid":true}}`, false, false},
		{"business failure", 200, `{"code":40000001,"msg":"invalid test-token"}`, false, false},
		{"auth", 200, `{"code":990300403}`, false, true},
		{"http auth", 401, `{"msg":"test-token"}`, false, true},
		{"timeout", 504, `{"code":200,"data":true}`, true, false},
		{"gateway text", 502, "bad gateway", true, false},
		{"service unavailable", 503, "upstream connect error test-token", true, false},
		{"service unavailable json", 503, `{"code":503}`, true, false},
		{"wrapped timeout", 200, `{"code":504}`, true, false},
		{"broken", 200, "not json", true, false},
		{"null", 200, `{"code":200,"data":null}`, true, false},
		{"missing code", 200, `{"data":true}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/meta/v1/app" {
					_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"project"}}`)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()
			bpm, err := New(srv.URL, "test-token").BPMTemplates(t.Context(), "project", "prod")
			if err != nil {
				t.Fatal(err)
			}
			_, err = bpm.CheckName(t.Context(), "close")
			var ambiguous *AmbiguousResponseError
			if err == nil || errors.As(err, &ambiguous) != tc.unknown || errors.Is(err, ErrAuthFailed) != tc.auth || strings.Contains(err.Error(), "test-token") {
				t.Fatalf("wrong error: %v", err)
			}
			if tc.status >= 500 && !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", tc.status)) {
				t.Fatalf("missing gateway status: %v", err)
			}
		})
	}
}

func TestBPMCancellationAndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta/v1/app":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]string{"key": "project"}})
		case bpmPath + "get":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	bpm, err := New(srv.URL, "test-token").BPMTemplates(t.Context(), "project", "prod")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bpm.Get(t.Context(), "close"); err == nil {
		t.Fatal("followed redirect")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := bpm.Unbound(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost context: %v", err)
	}
}

func TestBPMHTTPConflictKeepsSafeMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/meta/v1/app" {
			_, _ = fmt.Fprint(w, `{"code":200,"data":{"key":"project"}}`)
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = fmt.Fprint(w, `{"code":409,"msg":"revision mismatch for example-token"}`)
	}))
	defer srv.Close()
	bpm, err := New(srv.URL, "example-token").BPMTemplates(t.Context(), "project", "prod")
	if err != nil {
		t.Fatal(err)
	}
	err = bpm.Save(t.Context(), map[string]any{"appKey": "project"}, "revision")
	if err == nil || !strings.Contains(err.Error(), "revision mismatch") || strings.Contains(err.Error(), "example-token") {
		t.Fatalf("wrong conflict: %v", err)
	}
}
