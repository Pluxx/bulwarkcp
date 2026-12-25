package assistant

import (
	"context"
	"errors"

	"bulwarkcp/internal/packs/protocol"
)

// reasons are the failures that people see. The module names a code only; its own sentences are never shown.
var reasons = []*Failure{
	protocol.ErrCanceled, protocol.ErrTimeout, protocol.ErrTooLong, protocol.ErrFull, protocol.ErrRefused, protocol.ErrNoResult, protocol.ErrUnavailable,
	protocol.ErrBroken, protocol.ErrProtocol, protocol.ErrBadRequest, protocol.ErrInternal,
	{Code: "unavailable", Message: "The AI provider can't be reached at the moment. Try again in a few minutes."},
	{Code: "provider_limit", Message: "The limit of the account at the AI provider is reached. Try again later."},
	{Code: "key_refused", Message: "The AI provider refused the API key. An owner can change it in the settings."},
	{Code: "key_missing", Message: "There is no API key for the AI provider. An owner can enter it in the settings."},
	{Code: "billing", Message: "The account at the AI provider has no credit left or a billing problem. An owner has to solve it there."},
	{Code: "model_unknown", Message: "The AI provider doesn't know the chosen model. An owner can change it in the settings."},
	{Code: "retention", Message: "This model needs 30-day data retention, which is switched off in the Anthropic account. Choose another model or change it there."},
	{Code: "request_refused", Message: "The AI provider refused the request. Start a new conversation, or check the model in the settings."},
	{Code: "provider_unknown", Message: "The LLM Module doesn't know the chosen provider. Update it, or choose another one in the settings."},
	{Code: "own_address", Message: "The address of your AI server isn't valid. Check it in the settings."},
	{Code: "own_unavailable", Message: "Your AI server can't be reached, or its answer broke off. Check its address in the settings."},
	{Code: "own_refused", Message: "Your AI server refused the request. Check the address, the model and the key in the settings."},
}

var errUnknownReason = &Failure{Code: "provider_failed", Message: "The AI provider reported a problem that the panel doesn't know. Try again later."}

// explain leaves out what only the log should know.
func explain(ctx context.Context, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return protocol.ErrTimeout
	case ctx.Err() != nil:
		return ctx.Err()
	}
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		return err
	}
	for _, known := range reasons {
		if known.Code == f.Code {
			return known
		}
	}
	return errUnknownReason
}
