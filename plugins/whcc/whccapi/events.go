package whccapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// EventTypes are the order events the handler needs. order.accepted requires
// order.rejected (otherwise a rejection would produce no event).
var EventTypes = []string{"order.accepted", "order.rejected", "order.shipped", "order.cancelled"}

// PayloadVersion is the delivery format the handler parses (JSON).
const PayloadVersion = 2

// ErrBadSignature is returned for a delivery that fails verification.
var ErrBadSignature = errors.New("WHCC-Signature does not verify")

// VerifySignature checks a delivery's WHCC-Signature header against the raw
// body, as the Event Subscriptions docs describe: every v1 value is collected
// (two during a secret rotation), HMAC-SHA256 over "t.<raw body>" keyed with
// each secret used as an exact string, compared in constant time, ignoring hex
// case; a timestamp older than tolerance is rejected as a replay.
func VerifySignature(header string, body []byte, secrets []string, now time.Time, tolerance time.Duration) error {
	var ts string
	var sigs []string
	for _, el := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(el), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, strings.ToLower(v))
		}
	}
	if ts == "" || len(sigs) == 0 {
		return ErrBadSignature
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return ErrBadSignature
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		want := []byte(hex.EncodeToString(mac.Sum(nil)))
		for _, s := range sigs {
			if hmac.Equal(want, []byte(s)) {
				return nil
			}
		}
	}
	return ErrBadSignature
}

// Sign builds a WHCC-Signature header value (used by tests of the handler).
func Sign(secret string, ts time.Time, body []byte) string {
	t := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(t + "."))
	mac.Write(body)
	return "t=" + t + ",v1=" + strings.ToUpper(hex.EncodeToString(mac.Sum(nil)))
}

// Event is a version 2 delivery body (fields the plugin uses; others ignored).
type Event struct {
	EventType      string          `json:"EventType"`
	ConfirmationID string          `json:"ConfirmationId"`
	SequenceNumber string          `json:"SequenceNumber"`
	EntryID        string          `json:"EntryId"`
	Status         string          `json:"Status,omitempty"`
	OrderNumber    json.Number     `json:"OrderNumber,omitempty"`
	Errors         json.RawMessage `json:"Errors,omitempty"`
	ShippingInfo   json.RawMessage `json:"ShippingInfo,omitempty"`
}

// ParseEvent decodes a delivery body.
func ParseEvent(body []byte) (*Event, error) {
	var e Event
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, err
	}
	if e.EventType == "" || e.ConfirmationID == "" {
		return nil, errors.New("delivery has no EventType or ConfirmationId")
	}
	return &e, nil
}

// ReuseDecision explains whether an existing subscription can be reused.
type ReuseDecision struct {
	Subscription *Subscription
	Reason       string
}

// ChooseSubscription applies the reuse rules to an account's subscriptions:
// reuse one only if it points at callbackURI, selects the needed events, uses
// the payload version the handler parses, and secretAvailable says its signing
// secret is held in the environment. It returns nil when a new one is needed,
// with the reasons the candidates didn't fit.
func ChooseSubscription(subs []Subscription, callbackURI string, secretAvailable func(id string) bool) (*Subscription, []string) {
	var why []string
	for i := range subs {
		s := &subs[i]
		if s.Destination.CallbackURI != callbackURI {
			continue
		}
		switch {
		case s.Destination.Version != 0 && s.Destination.Version != PayloadVersion:
			why = append(why, s.ID+": payload version "+strconv.Itoa(s.Destination.Version)+", handler parses "+strconv.Itoa(PayloadVersion))
		case !SelectsAll(s.EventTypes, EventTypes):
			why = append(why, s.ID+": doesn't select "+strings.Join(EventTypes, ", "))
		case !secretAvailable(s.ID):
			why = append(why, s.ID+": its signing secret isn't available in the environment")
		default:
			return s, nil
		}
	}
	return nil, why
}

// SelectsAll reports whether eventTypes covers every needed type ("*" covers all).
func SelectsAll(eventTypes, needed []string) bool {
	if slices.Contains(eventTypes, "*") {
		return true
	}
	for _, n := range needed {
		if !slices.Contains(eventTypes, n) {
			return false
		}
	}
	return true
}

// EnsureResult is what EnsureSubscription did.
type EnsureResult struct {
	Subscription *Subscription
	Created      bool
	Skipped      []string // why existing ones weren't reused
}

// EnsureSubscription lists the account's subscriptions first, reuses a fitting
// one, and otherwise creates one with the given signing secret (so the secret is
// known to be the one in the environment) and an Idempotency-Key, then enables
// it. It never deletes anything and is meant to run once per integration, not
// per order.
func (c *Client) EnsureSubscription(ctx context.Context, callbackURI, description, secret, idempotencyKey string, secretAvailable func(id string) bool) (*EnsureResult, error) {
	subs, err := c.ListSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	if s, why := ChooseSubscription(subs, callbackURI, secretAvailable); s != nil {
		if s.Status != "active" {
			if s, err = c.EnableSubscription(ctx, s.ID); err != nil {
				return nil, err
			}
		}
		return &EnsureResult{Subscription: s}, nil
	} else {
		res := &EnsureResult{Skipped: why, Created: true}
		created, err := c.CreateSubscription(ctx, CreateSubscriptionRequest{
			Destination: Destination{Type: "webhook", CallbackURI: callbackURI, Version: PayloadVersion},
			EventTypes:  EventTypes, Description: description, SigningSecret: secret,
		}, idempotencyKey)
		if err != nil {
			return nil, err
		}
		created.SigningSecret = "" // the caller already holds it; don't carry it further
		enabled, err := c.EnableSubscription(ctx, created.ID)
		if err != nil {
			res.Subscription = created
			return res, err
		}
		res.Subscription = enabled
		return res, nil
	}
}
