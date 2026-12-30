package api

import (
	"context"
	"crypto/sha256"
	"net/http"
	"time"

	"bulwarkcp/internal/api/apigen"
	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/push"
	"bulwarkcp/internal/store/db"
)

var errOnlyBrowsers = problem(http.StatusConflict, "conflict", "Only a browser can show notifications.")

func (s *Server) GetPushKey(ctx context.Context, _ apigen.GetPushKeyRequestObject) (apigen.GetPushKeyResponseObject, error) {
	private, err := jobs.PushKey(ctx, s.Store, s.Box)
	if err != nil {
		return nil, err
	}
	key, err := push.PublicKey(private)
	return apigen.GetPushKey200JSONResponse{Key: key}, err
}

func (s *Server) SubscribePush(ctx context.Context, in apigen.SubscribePushRequestObject) (apigen.SubscribePushResponseObject, error) {
	session := who(ctx).Session
	if session == nil {
		return nil, errOnlyBrowsers
	}
	b := in.Body
	target := push.Target{Endpoint: b.Endpoint, Key: b.Key, Auth: b.Auth}
	if err := target.Check(); err != nil {
		return nil, badInput("endpoint", "%s", sentence(err))
	}
	sealed, err := s.Box.SealJSON(jobs.PushLabel, target)
	if err != nil {
		return nil, err
	}
	browser := sha256.Sum256([]byte(b.Endpoint))
	err = s.Store.SavePushSubscription(ctx, db.SavePushSubscriptionParams{
		SessionID: session.ID, Browser: browser[:], TargetEnc: sealed, Text: b.Text, DoneText: b.Done, FailedText: b.Failed,
		Agents: flag(b.Agents), Alerts: flag(b.Alerts), Jobs: flag(b.Jobs), CreatedAt: time.Now().Unix(),
	})
	return apigen.SubscribePush204Response{}, err
}

func (s *Server) UnsubscribePush(ctx context.Context, _ apigen.UnsubscribePushRequestObject) (apigen.UnsubscribePushResponseObject, error) {
	session := who(ctx).Session
	if session == nil {
		return nil, errOnlyBrowsers
	}
	return apigen.UnsubscribePush204Response{}, s.Store.DeletePushSubscription(ctx, session.ID)
}
