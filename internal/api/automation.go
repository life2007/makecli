// Package api: public automation configuration and execution-history requests.
package api

import (
	"context"
	"encoding/json"
	"fmt"
)

// AutomationRequest accepts only the operations available to an app user.
func (c *Client) AutomationRequest(ctx context.Context, op, app string, body map[string]any) (json.RawMessage, error) {
	const meta = "/meta/v1/automation"
	var path, target string
	switch op {
	case "get", "create", "update", "status":
		path = meta
		target = "MakeService." + map[string]string{"get": "GetResource", "create": "CreateResource", "update": "UpdateResource", "status": "StatusResource"}[op]
	case "validate":
		path = "/meta/automation/validate"
	case "list":
		path = "/workflow/v1/automation/task/page"
	case "runs", "run":
		path = "/workflow/v1/automation/runtime-log/run/" + map[string]string{"runs": "list", "run": "get"}[op]
	default:
		return nil, fmt.Errorf("unknown automation operation %q", op)
	}
	var res struct {
		Code       int
		Msg        string
		Data       json.RawMessage
		Pagination json.RawMessage
	}
	if err := c.ForApp(app).requestContext(ctx, "POST", target, path, body, &res); err != nil {
		return nil, err
	}
	if res.Code == 401 {
		return nil, authFailedErr(res.Code, res.Msg)
	}
	if res.Code != 200 {
		return nil, fmt.Errorf("automation %s: %s (%d)", op, res.Msg, res.Code)
	}
	if len(res.Pagination) > 0 && string(res.Pagination) != "null" {
		return json.Marshal(map[string]json.RawMessage{"data": res.Data, "pagination": res.Pagination})
	}
	return res.Data, nil
}
