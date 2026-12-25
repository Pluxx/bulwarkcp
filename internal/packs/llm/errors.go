package llm

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"bulwarkcp/internal/packs/protocol"
)

// outOfCredit covers the reasons for which waiting doesn't help. OpenAI sends them with the status for "too many requests".
func (e *apiError) outOfCredit() bool {
	return e.status == http.StatusPaymentRequired || e.has("insufficient_quota", "credit_balance_exhausted") ||
		slices.ContainsFunc(e.words, func(w string) bool {
			return strings.HasSuffix(w, "_spend_limit_exceeded") || strings.HasSuffix(w, "_usage_limit_exceeded")
		})
}

func (e *apiError) has(words ...string) bool {
	return slices.ContainsFunc(e.words, func(w string) bool { return slices.Contains(words, w) })
}

func (t target) fail(code, message string) error {
	return &protocol.Failure{Code: code, Message: message}
}

// problem puts an error of the provider into words. It never repeats anything the provider wrote.
func (t target) problem(err error) error {
	if known, ok := errors.AsType[*protocol.Failure](err); ok {
		return known
	}
	if errors.Is(err, errTooMuch) || errors.Is(err, bufio.ErrTooLong) {
		return protocol.ErrTooLong
	}
	e, ok := errors.AsType[*apiError](err)
	if t.own {
		if !ok || e.status < 400 {
			return t.fail("own_unavailable", "Your AI server can't be reached, or its answer broke off. Check its address in the settings.")
		}
		return t.fail("own_refused", fmt.Sprintf("Your AI server answered with the error %d. Check the address, the model and the key in the settings.", e.status))
	}
	if !ok {
		return t.unavailable()
	}
	switch {
	case e.has("API_KEY_INVALID"), e.status == http.StatusUnauthorized:
		return t.fail("key_refused", t.name+" refused the API key. An owner can change it in the settings.")
	case t.Provider == Google && e.has("FAILED_PRECONDITION"):
		return t.fail("billing", "Google offers no free use in this country. An owner has to switch on billing for the project of the API key.")
	case e.outOfCredit():
		return t.fail("billing", "The account at "+t.name+" has no credit left or reached its spending limit. An owner has to solve it there.")
	case e.status == http.StatusForbidden:
		return t.fail("key_refused", t.name+" doesn't allow this with the API key. An owner can check its rights there.")
	case e.status == http.StatusNotFound, e.has("model_not_found", "invalid_model"):
		return t.fail("model_unknown", t.name+" doesn't know the model "+t.Model+". An owner can change it in the settings.")
	case e.status == http.StatusRequestEntityTooLarge, e.has("context_length_exceeded"):
		return protocol.ErrFull
	case e.status == http.StatusTooManyRequests, e.has("rate_limit_exceeded"):
		return t.fail("provider_limit", "The limit of the account at "+t.name+" is reached. Try again later.")
	case e.status >= 400 && e.status < 500 && e.status != http.StatusRequestTimeout:
		return t.fail("request_refused", t.name+" refused the request. Start a new conversation, or check the model in the settings.")
	}
	return t.unavailable()
}

func (t target) unavailable() error {
	return t.fail("unavailable", t.name+" can't be reached at the moment. Try again in a few minutes.")
}

// explain turns any error of a call into a Failure. That the request was canceled or took too long goes before what the
// connection says about it.
func (t target) explain(ctx context.Context, err error) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return protocol.ErrTimeout
	case ctx.Err() != nil:
		return protocol.ErrCanceled
	}
	return t.problem(err)
}
