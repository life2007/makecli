// Automation commands configure a rule and inspect its execution history.
package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/qfeius/makecli/internal/api"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func init() { rootCmd.AddCommand(newAutomationCmd()) }

type automationOptions struct {
	app, role, output, file, action, key, status, keyword, schedule, from, to string
	triggers                                                                  []string
	page, size                                                                int
	confirm                                                                   bool
}

func newAutomationCmd() *cobra.Command {
	var target automationOptions
	root := &cobra.Command{Use: "automation", Short: "Configure automations and inspect their runs", SilenceUsage: true}
	p := root.PersistentFlags()
	p.StringVar(&target.app, "app", "", "application key (defaults to the current project)")
	p.StringVar(&target.role, "appRole", "", "target app role: prod or beta")
	p.StringVar(&target.output, "output", "json", "output format: json")
	run := &cobra.Command{Use: "run", Short: "Inspect past automation runs"}
	root.AddCommand(run)
	for _, spec := range []struct {
		op, use, short string
		n              int
	}{
		{"list", "list", "List automations", 0}, {"get", "get <key>", "Read an automation definition", 1}, {"validate", "validate", "Check a definition without saving it", 0}, {"create", "create", "Create a disabled automation", 0}, {"update", "update <key>", "Replace a definition without changing its enabled status", 1}, {"enable", "enable <key>", "Start an automation", 1}, {"disable", "disable <key>", "Stop future triggers", 1}, {"runs", "list", "List execution records", 0}, {"run", "get <run-id>", "Inspect a run and its action results", 1},
	} {
		op := spec.op
		var o automationOptions
		c := &cobra.Command{Use: spec.use, Short: spec.short, SilenceUsage: true, Args: cobra.ExactArgs(spec.n), RunE: func(c *cobra.Command, args []string) error {
			o.app, o.role, o.output = target.app, target.role, target.output
			return o.execute(c, op, args)
		}}
		f := c.Flags()
		switch op {
		case "create", "validate", "update":
			f.StringVarP(&o.file, "file", "f", "", "complete automation definition (JSON or YAML)")
			_ = c.MarkFlagRequired("file")
		}
		if op == "validate" {
			f.StringVar(&o.action, "action", "create", "create, update or enable")
		}
		if op == "update" {
			f.BoolVar(&o.confirm, "confirm", false, "apply changes to an enabled automation")
		}
		if op == "list" || op == "runs" {
			f.IntVar(&o.page, "page", 1, "page number")
			f.IntVar(&o.size, "size", 20, "page size")
			f.StringVar(&o.status, "status", "", "filter by status")
		}
		if op == "list" {
			f.StringVar(&o.keyword, "keyword", "", "search task names")
			f.StringSliceVar(&o.triggers, "trigger-type", nil, "filter by trigger DSL type")
			f.StringVar(&o.schedule, "schedule-mode", "", "filter by schedule mode")
		}
		if op == "runs" {
			f.StringVar(&o.key, "key", "", "automation key")
			_ = c.MarkFlagRequired("key")
			f.StringVar(&o.from, "from", "", "earliest start time")
			f.StringVar(&o.to, "to", "", "latest start time")
		}
		if op == "run" || op == "runs" {
			run.AddCommand(c)
		} else {
			root.AddCommand(c)
		}
	}
	return root
}

func loadAutomation(file string) (map[string]any, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var def map[string]any
	var dec interface{ Decode(any) error }
	if json.Valid(raw) {
		j := json.NewDecoder(bytes.NewReader(raw))
		j.UseNumber()
		dec = j
	} else {
		dec = yaml.NewDecoder(bytes.NewReader(raw))
	}
	if err = dec.Decode(&def); err != nil {
		return nil, fmt.Errorf("invalid automation file: %w", err)
	}
	var extra any
	if err = dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("expected a single automation definition")
	}
	if key, ok := def["key"].(string); !ok || strings.TrimSpace(key) == "" || def["type"] != "Make.Automation" || def["properties"] == nil {
		return nil, fmt.Errorf("expected a complete Make.Automation definition with key and properties")
	}
	delete(def, "_notice")
	return def, nil
}

func (o automationOptions) execute(cmd *cobra.Command, op string, args []string) error {
	if o.output != "json" {
		return fmt.Errorf("use --output json")
	}
	if o.role != "prod" && o.role != "beta" {
		return fmt.Errorf("specify --appRole prod or beta")
	}
	if (op == "list" || op == "runs") && (o.page < 1 || o.size < 1 || o.size > 100) {
		return fmt.Errorf("page must be positive and size must be 1–100")
	}
	appKey, err := (appVariableOptions{appKey: o.app}).resolveAppKey()
	if err != nil {
		return err
	}
	client, err := newClientFromProfile(api.WithDebug(false, api.DebugText))
	if err != nil {
		return err
	}
	app, err := client.GetAppContext(cmd.Context(), appKey)
	if err != nil {
		return err
	}
	env := api.EnvProduction
	if app.Key != appKey {
		return fmt.Errorf("application lookup returned a different key")
	}
	if o.role == "beta" {
		env = api.EnvBeta
	}
	appKey, err = app.KeyForEnv(env)
	if err != nil {
		return err
	}
	call := func(op string, b map[string]any) (json.RawMessage, error) {
		b["appKey"] = appKey
		return client.AutomationRequest(cmd.Context(), op, appKey, b)
	}
	var key string
	if len(args) > 0 {
		key = args[0]
	}
	resource := func() map[string]any { return map[string]any{"key": key, "type": "Make.Automation"} }
	get := func() (map[string]any, error) {
		raw, e := call("get", resource())
		if e != nil {
			return nil, e
		}
		var d map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if e := dec.Decode(&d); e != nil {
			return nil, e
		}
		if d["key"] != key || d["appKey"] != appKey {
			return nil, fmt.Errorf("definition does not match the requested application and key")
		}
		return d, nil
	}
	printData := func(data any) error { return writeJSONTo(cmd.OutOrStdout(), data) }
	switch op {
	case "get":
		d, e := get()
		if e != nil {
			return e
		}
		return printData(d)
	case "runs", "list", "run":
		b := map[string]any{}
		if op == "run" {
			b["runId"] = key
		} else {
			b["pagination"] = map[string]int{"page": o.page, "size": o.size}
			for k, v := range map[string]string{"status": o.status, "key": o.key, "startedAtFrom": o.from, "startedAtTo": o.to, "keyword": o.keyword, "scheduleMode": o.schedule} {
				if v != "" {
					b[k] = v
				}
			}
			if len(o.triggers) > 0 {
				b["triggerTypes"] = o.triggers
			}
		}
		raw, e := call(op, b)
		if e != nil {
			return e
		}
		return printData(raw)
	}
	var want string
	if op == "enable" || op == "disable" {
		want = op + "d"
		b := resource()
		b["status"] = want
		if _, e := call("status", b); e != nil {
			return e
		}
	} else {
		d, e := loadAutomation(o.file)
		if e != nil {
			return e
		}
		if key != "" && key != d["key"] {
			return fmt.Errorf("file key differs from requested automation")
		}
		key = d["key"].(string)
		if a, ok := d["appKey"]; ok && a != appKey {
			return fmt.Errorf("file appKey differs from target application")
		}
		d["appKey"] = appKey
		action := op
		if op == "validate" {
			action = o.action
		}
		if action != "create" && action != "update" && action != "enable" {
			return fmt.Errorf("invalid validation action")
		}
		want = "disabled"
		var previous map[string]any
		if action == "update" {
			previous, e = get()
			if e != nil {
				return e
			}
			want, _ = previous["status"].(string)
			if want != "enabled" && want != "disabled" {
				return fmt.Errorf("cannot determine current status")
			}
		}
		if action == "enable" {
			want = "enabled"
		}
		if st, ok := d["status"]; ok && st != want && action != "enable" {
			return fmt.Errorf("use enable or disable to change status")
		}
		d["status"] = want
		mode := "SAVE_DRAFT"
		if want == "enabled" {
			mode = "ENABLE_STRICT"
		}
		raw, e := call("validate", map[string]any{"key": key, "action": strings.ToUpper(action), "mode": mode, "automation": d})
		if e != nil {
			return e
		}
		var v struct{ Valid *bool }
		if e = json.Unmarshal(raw, &v); e != nil || v.Valid == nil {
			return fmt.Errorf("missing validation result")
		}
		if op == "validate" || !*v.Valid {
			if e := printData(raw); e != nil {
				return e
			}
			if !*v.Valid {
				return fmt.Errorf("automation validation failed; see diagnostics")
			}
			return nil
		}
		if op == "update" {
			var changed []string
			automationDiff("", previous, d, &changed)
			sort.Strings(changed)
			if _, err := fmt.Fprintln(cmd.ErrOrStderr(), "Changed paths:", strings.Join(changed, ", ")); err != nil {
				return err
			}
			if want == "enabled" && !o.confirm {
				return fmt.Errorf("review the definition, then pass --confirm to update the enabled rule")
			}
		}
		if _, e = call(op, d); e != nil {
			return fmt.Errorf("%w; check automation get %s before retrying", e, key)
		}
	}
	d, e := get()
	if e != nil {
		return fmt.Errorf("write accepted; read back %s before retrying: %w", key, e)
	}
	if d["status"] != want {
		return fmt.Errorf("write accepted but expected status %s not confirmed", want)
	}
	return printData(map[string]any{"key": key, "appKey": appKey, "status": want})
}

// Report paths, including removals, without printing old or new field values.
func automationDiff(path string, before, after any, changes *[]string) {
	if a, ok := before.(map[string]any); ok {
		if b, ok := after.(map[string]any); ok {
			keys := map[string]bool{}
			for k := range a {
				keys[k] = true
			}
			for k := range b {
				keys[k] = true
			}
			for k := range keys {
				next := k
				if path != "" {
					next = path + "." + k
				}
				x, old := a[k]
				y, newKey := b[k]
				if old != newKey {
					*changes = append(*changes, next)
				} else {
					automationDiff(next, x, y, changes)
				}
			}
			return
		}
	}
	if a, ok := before.([]any); ok {
		if b, ok := after.([]any); ok && len(a) == len(b) {
			for i := range a {
				automationDiff(fmt.Sprintf("%s[%d]", path, i), a[i], b[i], changes)
			}
			return
		}
	}
	x, _ := json.Marshal(before)
	y, _ := json.Marshal(after)
	if !bytes.Equal(x, y) {
		*changes = append(*changes, path)
	}
}
