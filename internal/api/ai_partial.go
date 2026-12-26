package api

import (
	"context"
	"encoding/json"

	"bulwarkcp/internal/store/db"
)

// complete fills up the input of a tool that takes only what changes. The rest comes from what is stored now, so a model
// neither has to repeat it nor can damage it. The person approves the complete result.
func (s *Server) complete(ctx context.Context, c toolCaller, t toolSpec, args map[string]any) error {
	body, ok := args["body"].(map[string]any)
	if !t.Partial || !ok {
		return nil
	}
	now, err := s.storedBody(c.as(ctx), c, t, args)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(now)
	if err != nil {
		return err
	}
	if now, err = decodeArgs(raw); err != nil {
		return err
	}
	args["body"] = merge(now, body)
	return nil
}

func (s *Server) storedBody(ctx context.Context, c toolCaller, t toolSpec, args map[string]any) (map[string]any, error) {
	if t.Name == "update_site" || t.Name == "preview_site" {
		config, err := s.siteConfig(ctx, c, args)
		return map[string]any{"config": config}, err
	}
	id, err := argID(args["id"])
	if err != nil {
		return nil, err
	}
	if t.Name == "update_cron" {
		siteID, _ := argID(args["site_id"])
		row, err := s.Store.GetCronJob(ctx, db.GetCronJobParams{ID: id, SiteID: siteID})
		return cronBody(row), notFoundOr(err)
	}
	row, err := s.stack(ctx, s.Store.Queries, id)
	if err != nil {
		return nil, err
	}
	// Without recipe, Compose file and variables the stored ones stay.
	stack := stackOut(row)
	return map[string]any{"name": stack.Name, "limits": stack.Limits, "ports": stack.Ports}, nil
}

func cronBody(row db.CronJob) map[string]any {
	return map[string]any{
		"name": row.Name, "schedule": row.Schedule, "once_at": row.OnceAt, "catch_up": row.CatchUp != 0,
		"command": fromJSON[[]any](row.Command), "timeout_s": row.TimeoutS, "enabled": row.Enabled != 0,
	}
}

// merge puts one object over another. Lists and plain values are replaced as a whole.
func merge(now, change map[string]any) map[string]any {
	for key, next := range change {
		inner, isObject := next.(map[string]any)
		old, wasObject := now[key].(map[string]any)
		if isObject && wasObject {
			next = merge(old, inner)
		}
		now[key] = next
	}
	return now
}
