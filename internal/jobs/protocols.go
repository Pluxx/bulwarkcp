package jobs

import (
	"context"
	"errors"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/store/db"
)

// These are "1" while an owner has switched a protocol off for all sites.
const (
	SettingHTTP2Off = "http2_off"
	SettingHTTP3Off = "http3_off"
)

// ProtocolsArgs: Previous is what the settings go back to when nginx refuses.
type ProtocolsArgs struct {
	HTTP2, HTTP3                 bool
	PreviousHTTP2, PreviousHTTP3 bool
}

func ProtocolsSpec(a ProtocolsArgs) Spec {
	return Spec{Kind: "nginx.protocols", Title: "Change the protocols of the web server", Lock: SystemLock, Args: a}
}

func init() {
	Handle("nginx.protocols", func(ctx context.Context, r *Run, a ProtocolsArgs) error {
		_, err := r.Agent.NginxProtocols(ctx, ops.NginxProtocolsIn{Http2: a.HTTP2, HTTP3: a.HTTP3})
		if err == nil {
			return nil
		}
		off := map[bool]string{true: "0", false: "1"}
		clean := context.WithoutCancel(ctx)
		return errors.Join(err,
			r.Store.Tx(clean, func(q *db.Queries) error {
				return errors.Join(
					q.SetSetting(clean, db.SetSettingParams{Key: SettingHTTP2Off, Value: off[a.PreviousHTTP2]}),
					q.SetSetting(clean, db.SetSettingParams{Key: SettingHTTP3Off, Value: off[a.PreviousHTTP3]}),
					RecordSettings(clean, q, r.Box, map[string]bool{"http2": a.HTTP2, "http3": a.HTTP3}, map[string]bool{"http2": a.PreviousHTTP2, "http3": a.PreviousHTTP3}))
			}))
	})
}
