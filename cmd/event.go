/**
 * [INPUT]: 依赖 cmd/client、cmd/output、internal/api、Cobra 和 tablewriter
 * [OUTPUT]: 提供 event 命令组、目录和事件组查询、共享输出与分页
 * [POS]: cmd/ 的事件与回调入口，--app 指定实际环境 App key
 * [PROTOCOL]: 变更时更新此头部，然后检查 AGENTS.md
 */

package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/olekukonko/tablewriter"
	"github.com/qfeius/makecli/internal/api"
	"github.com/spf13/cobra"
)

func newEventCmd() *cobra.Command {
	subscription := eventCommandGroup("subscription", "Manage event subscriptions",
		newEventSubscriptionListCmd(), newEventSubscriptionGetCmd(), newEventSubscriptionCreateCmd(),
		newEventSubscriptionUpdateCmd(), newEventSubscriptionDeleteCmd())
	notification := eventCommandGroup("notification", "Inspect and retry event notifications",
		newEventNotificationListCmd(), newEventNotificationGetCmd(), newEventNotificationRetryCmd())
	cmd := eventCommandGroup("event", "Manage event subscriptions and inspect delivery",
		newEventCatalogCmd(), subscription, notification)
	cmd.Long = `Manage event subscriptions and inspect delivery.

Guides
  Event and callback setup         https://zhishuqifei.feishu.cn/docx/QCXpdmXINoQXYgx33TbczdmTn8g
  Callback receiver development    https://zhishuqifei.feishu.cn/docx/UAWzdsBsToLdyux4DZOcAocgneh`
	return cmd
}

func eventCommandGroup(use, short string, children ...*cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use: use, Short: short, Args: cobra.NoArgs, SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	cmd.AddCommand(children...)
	return cmd
}

type eventOptions struct {
	appKey string
	output string
}

func (o *eventOptions) addFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&o.appKey, "app", "", "actual environment app key (required)")
	_ = cmd.MarkFlagRequired("app")
	addOutputFlag(cmd, &o.output)
}

func (o eventOptions) client() (*api.Client, string, error) {
	output, err := resolveOutputFormat(o.output)
	if err != nil {
		return nil, "", err
	}
	// Like the Agent configuration API, Change takes the actual App key (up to 128 characters).
	if err := validAgentAppKey(o.appKey); err != nil {
		return nil, "", err
	}
	client, err := newClientFromProfile()
	return client, output, err
}

type eventListOptions struct {
	eventOptions
	page int
	size int
}

func (o *eventListOptions) addFlags(cmd *cobra.Command) {
	o.eventOptions.addFlags(cmd)
	cmd.Flags().IntVar(&o.page, "page", 1, "page number to fetch (starts from 1)")
	cmd.Flags().IntVar(&o.size, "size", 20, "number of results per page (1–100)")
}

func (o eventListOptions) client() (*api.Client, string, error) {
	if o.page < 1 || o.size < 1 || o.size > 100 {
		return nil, "", fmt.Errorf("--page must be at least 1 and --size must be between 1 and 100")
	}
	return o.eventOptions.client()
}

const eventCatalogRecordEvents = `Record event types
  make.record.created  A new record was created.
  make.record.updated  A record's fields or status changed, including when a deleted record is restored.
  make.record.deleted  A record was deleted in Make (soft delete).`

func newEventCatalogCmd() *cobra.Command {
	var opts eventOptions
	cmd := &cobra.Command{
		Use: "catalog", Short: "List subscribable objects and events", Args: cobra.NoArgs, SilenceUsage: true,
		Long:    "List subscribable objects and events. Each row shows the events supported by that object.\n\n" + eventCatalogRecordEvents,
		Example: "  makecli event catalog --app expense_app_beta_ --context test",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, output, err := opts.client()
			if err != nil {
				return err
			}
			catalog, err := client.GetEventCatalog(cmd.Context(), opts.appKey)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if output == outputJSON {
				return writeJSONTo(w, map[string]any{"data": catalog})
			}
			if len(catalog.Objects) == 0 {
				_, err := fmt.Fprintf(w, "No subscribable objects found in app %q.\n", opts.appKey)
				return err
			}
			rows := make([][]string, 0, len(catalog.Objects))
			for _, object := range catalog.Objects {
				rows = append(rows, []string{object.Key, object.Name, strings.Join(object.EventTypes, ", ")})
			}
			if err := writeEventTable(w, []any{"OBJECT KEY", "NAME", "EVENTS"}, rows); err != nil {
				return err
			}
			_, err = fmt.Fprintf(w, "\n%s\n", eventCatalogRecordEvents)
			return err
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func newEventSubscriptionListCmd() *cobra.Command {
	var opts eventListOptions
	var name string
	cmd := &cobra.Command{
		Use: "list", Short: "List event subscriptions in an app", Args: cobra.NoArgs, SilenceUsage: true,
		Example: "  makecli event subscription list --app expense_app_beta_ --name expenses",
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, output, err := opts.client()
			if err != nil {
				return err
			}
			items, page, err := client.ListEventSubscriptions(cmd.Context(), opts.appKey, name, opts.page, opts.size)
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if output == outputJSON {
				return writeEventPage(w, items, len(items), page)
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Name, fmt.Sprint(len(item.EventSubscriptions)), item.Callback.URL, item.UpdatedAt})
			}
			return writeEventList(w, "event subscriptions", page.Total,
				[]any{"SUBSCRIPTION ID", "NAME", "OBJECTS", "CALLBACK URL", "UPDATED AT"}, rows)
		},
	}
	opts.addFlags(cmd)
	cmd.Flags().StringVar(&name, "name", "", "filter by subscription name")
	return cmd
}

func newEventSubscriptionGetCmd() *cobra.Command {
	var opts eventOptions
	cmd := &cobra.Command{
		Use: "get <subscription-id>", Short: "Show an event subscription", Args: cobra.ExactArgs(1), SilenceUsage: true,
		Example: "  makecli event subscription get <subscription-id> --app expense_app_beta_",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, output, err := opts.client()
			if err != nil {
				return err
			}
			subscription, err := client.GetEventSubscription(cmd.Context(), opts.appKey, args[0])
			if err != nil {
				return err
			}
			w := cmd.OutOrStdout()
			if output == outputJSON {
				return writeJSONTo(w, map[string]any{"data": subscription})
			}
			if err := writeEventFields(w, [][2]string{
				{"Subscription ID", subscription.ID}, {"Name", subscription.Name}, {"App", subscription.AppKey},
				{"Callback URL", subscription.Callback.URL}, {"Encryption", fmt.Sprint(subscription.Callback.EncryptionEnabled)},
				{"Config version", subscription.ConfigVersion}, {"Deleted", fmt.Sprint(subscription.Deleted)},
				{"Updated at", subscription.UpdatedAt},
			}); err != nil {
				return err
			}
			rows := make([][]string, 0, len(subscription.EventSubscriptions))
			for _, item := range subscription.EventSubscriptions {
				pending, blocked := "", ""
				if item.DeliverySummary != nil {
					pending = fmt.Sprint(item.DeliverySummary.PendingCount)
					if id := item.DeliverySummary.BlockedNotificationID; id != nil {
						blocked = *id
					}
				}
				rows = append(rows, []string{item.EntityKey, strings.Join(item.EventTypes, ", "), pending, blocked})
			}
			if len(rows) == 0 {
				return nil
			}
			return writeEventTable(w, []any{"OBJECT KEY", "EVENTS", "PENDING", "BLOCKED NOTIFICATION"}, rows)
		},
	}
	opts.addFlags(cmd)
	return cmd
}

func writeEventPage(w io.Writer, data any, count int, page *api.EventPagination) error {
	return writeJSONTo(w, map[string]any{
		"data": data,
		"pagination": map[string]any{
			"count": count, "page": page.Page, "size": page.Size, "total": page.Total,
		},
	})
}

func writeEventList(w io.Writer, label string, total int64, headers []any, rows [][]string) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintf(w, "No %s found on this page.\n", label)
		return err
	}
	if err := writeEventTable(w, headers, rows); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "\nShowing %d of %d %s\n", len(rows), total, label)
	return err
}

func writeEventTable(w io.Writer, headers []any, rows [][]string) error {
	table := tablewriter.NewTable(w)
	table.Header(headers...)
	if err := table.Bulk(rows); err != nil {
		return err
	}
	return table.Render()
}

func writeEventFields(w io.Writer, fields [][2]string) error {
	for _, field := range fields {
		if field[1] == "" {
			continue
		}
		if _, err := fmt.Fprintf(w, "%-25s %s\n", field[0]+":", field[1]); err != nil {
			return err
		}
	}
	return nil
}
