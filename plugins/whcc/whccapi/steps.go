package whccapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// The Quick Start, one function per step. Each step follows the `actions` links
// WHCC returns instead of building URLs, except where the docs say a route has no
// action (calculate) or give the path for the first call (the catalog).

// Step1ListProducts lists the catalog (GET /v1/catalog/products), following
// nextCursor to the end. q filters by name; category by category.ref.
func (c *Client) Step1ListProducts(ctx context.Context, q, category string) ([]ProductSummary, error) {
	var all []ProductSummary
	cursor := ""
	for page := 0; page < 50; page++ {
		v := url.Values{"limit": {"200"}}
		if q != "" {
			v.Set("q", q)
		}
		if category != "" {
			v.Set("category", category)
		}
		if cursor != "" {
			v.Set("cursor", cursor)
		}
		var out ProductList
		if _, err := c.Do(ctx, http.MethodGet, "/v1/catalog/products?"+v.Encode(), nil, "", &out); err != nil {
			return nil, err
		}
		all = append(all, out.Products...)
		if out.NextCursor == "" {
			return all, nil
		}
		cursor = out.NextCursor
	}
	return all, errors.New("WHCC catalog: too many pages")
}

// FindProduct returns the catalog entry whose ref is exactly ref.
func FindProduct(list []ProductSummary, ref string) (*ProductSummary, error) {
	for i := range list {
		if list[i].Ref == ref {
			return &list[i], nil
		}
	}
	return nil, fmt.Errorf("product %q is not in this account's WHCC catalog", ref)
}

// Step2GetProduct reads a product's detail by following its actions.detail link.
func (c *Client) Step2GetProduct(ctx context.Context, p *ProductSummary) (*Product, error) {
	a, ok := p.Actions["detail"]
	if !ok {
		return nil, fmt.Errorf("product %q has no detail action", p.Ref)
	}
	var out Product
	if _, err := c.Do(ctx, a.Method, a.URL, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Step3ChooseOptions sends the selections chosen so far to the Catalog Explorer
// (the product's actions.resolveConfiguration). It fills in defaults, reports
// choices that don't fit, prices the configuration, and returns createItem.
func (c *Client) Step3ChooseOptions(ctx context.Context, p *Product, selections map[string]any, quantity int) (*Explorer, error) {
	a, ok := p.Actions["resolveConfiguration"]
	if !ok {
		return nil, fmt.Errorf("product %q has no resolveConfiguration action", p.Ref)
	}
	if selections == nil {
		selections = map[string]any{}
	}
	var out Explorer
	if _, err := c.Do(ctx, a.Method, a.URL, ExplorerRequest{Selections: selections, Quantity: quantity}, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Step4BuildProduct creates configured products with the product's actions.create
// link. Build isn't idempotent: every call creates new items, so never resend it
// to check on items. Poll with Step4Poll instead.
func (c *Client) Step4BuildProduct(ctx context.Context, p *Product, items []CreateItem) (*ConfiguredProducts, error) {
	a, ok := p.Actions["create"]
	if !ok {
		return nil, fmt.Errorf("product %q has no create action", p.Ref)
	}
	var out ConfiguredProducts
	if _, err := c.Do(ctx, a.Method, a.URL, map[string]any{"configuredProducts": items}, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PollOptions controls Step4Poll's backoff.
type PollOptions struct {
	First, Max, Budget time.Duration
}

// DefaultPoll starts at 5 s and backs off toward 30 s, as the docs advise.
var DefaultPoll = PollOptions{First: 5 * time.Second, Max: 30 * time.Second, Budget: 4 * time.Minute}

// Step4Poll follows actions.poll until no item is processing (or the budget
// runs out). It returns the last response: actions.submit means every item is
// ready, actions.fix that at least one is failed or not-found.
func (c *Client) Step4Poll(ctx context.Context, built *ConfiguredProducts, opt PollOptions) (*ConfiguredProducts, error) {
	cur := built
	wait := opt.First
	deadline := time.Now().Add(opt.Budget)
	for {
		poll, ok := cur.Actions["poll"]
		if !ok || !anyProcessing(cur.Items) {
			return cur, nil
		}
		if time.Now().After(deadline) {
			return cur, errors.New("WHCC items are still processing; poll again later")
		}
		select {
		case <-ctx.Done():
			return cur, ctx.Err()
		case <-time.After(wait):
		}
		var next ConfiguredProducts
		if _, err := c.Do(ctx, poll.Method, poll.URL, nil, "", &next); err != nil {
			return cur, err
		}
		cur = &next
		wait = min(wait*2, opt.Max)
	}
}

// PollIDs reads configured products by id (GET /v1/commerce/configured-products?ids=…).
// Used when an app resumes after the build response is gone.
func (c *Client) PollIDs(ctx context.Context, ids []string) (*ConfiguredProducts, error) {
	if len(ids) == 0 || len(ids) > 50 {
		return nil, errors.New("poll needs 1 to 50 ids")
	}
	q := ""
	for i, id := range ids {
		if i > 0 {
			q += ","
		}
		q += url.QueryEscape(id)
	}
	var out ConfiguredProducts
	if _, err := c.Do(ctx, http.MethodGet, "/v1/commerce/configured-products?ids="+q, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func anyProcessing(items []ConfiguredProduct) bool {
	for _, it := range items {
		if it.Status == "processing" {
			return true
		}
	}
	return false
}

// EditLink asks for a link that opens a configured product in the WHCC editor.
// The returned URL carries a session token: callers must not log or store it.
func (c *Client) EditLink(ctx context.Context, configuredProductID string, req EditLinkRequest) (string, error) {
	var out struct {
		Actions Actions `json:"actions"`
	}
	path := "/v1/commerce/configured-products/" + url.PathEscape(configuredProductID) + "/edit-link"
	if _, err := c.Do(ctx, http.MethodPost, path, req, "", &out); err != nil {
		return "", err
	}
	edit, ok := out.Actions["edit"]
	if !ok || edit.URL == "" {
		return "", errors.New("WHCC returned no edit link")
	}
	return edit.URL, nil
}

// Step5Calculate prices and validates a basket without submitting it
// (POST /v1/commerce/submissions/calculate). It takes no Idempotency-Key.
func (c *Client) Step5Calculate(ctx context.Context, req SubmissionRequest) (*Submission, error) {
	var out Submission
	if _, err := c.Do(ctx, http.MethodPost, "/v1/commerce/submissions/calculate", req, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Step6Submit submits the basket (POST /v1/commerce/submissions). idempotencyKey
// is required: save it with the order before sending, and reuse it on retry so a
// timeout can't place the order twice. submitAction may be the poll response's
// actions.submit; when empty the documented path is used.
func (c *Client) Step6Submit(ctx context.Context, submitAction *Action, req SubmissionRequest, idempotencyKey string) (*Submission, error) {
	if idempotencyKey == "" {
		return nil, errors.New("an Idempotency-Key is required to submit")
	}
	target, method := "/v1/commerce/submissions", http.MethodPost
	if submitAction != nil && submitAction.URL != "" {
		target, method = submitAction.URL, submitAction.Method
	}
	var out Submission
	if _, err := c.Do(ctx, method, target, req, idempotencyKey, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Step7GetSubmission reads a submission once, by its actions.detail link (or by
// id). Events can't report a submission that failed before any order existed, so
// read it once after it settles.
func (c *Client) Step7GetSubmission(ctx context.Context, detail *Action, submissionID string) (*Submission, error) {
	target := "/v1/commerce/submissions/" + url.PathEscape(submissionID)
	if detail != nil && detail.URL != "" {
		target = detail.URL
	}
	var out Submission
	if _, err := c.Do(ctx, http.MethodGet, target, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Step7ReadWhenSettled waits, then reads the submission; if it hasn't settled it
// reads again later, a few times with growing gaps (not a tight loop).
func (c *Client) Step7ReadWhenSettled(ctx context.Context, detail *Action, submissionID string, waits []time.Duration) (*Submission, error) {
	var last *Submission
	for _, w := range waits {
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(w):
		}
		s, err := c.Step7GetSubmission(ctx, detail, submissionID)
		if err != nil {
			return last, err
		}
		last = s
		if s.Settled() {
			return s, nil
		}
	}
	return last, nil
}

// ---- event subscriptions (account-level) ----

const subsPath = "/v1/fulfillment/event-subscriptions"

// ListSubscriptions lists the account's event subscriptions (no secrets).
func (c *Client) ListSubscriptions(ctx context.Context) ([]Subscription, error) {
	var out struct {
		Items []Subscription `json:"items"`
	}
	if _, err := c.Do(ctx, http.MethodGet, subsPath, nil, "", &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// CreateSubscription creates a subscription. The response carries signingSecret
// once; the caller must keep it in memory or a secret store, never in notes.
func (c *Client) CreateSubscription(ctx context.Context, req CreateSubscriptionRequest, idempotencyKey string) (*Subscription, error) {
	var out Subscription
	if _, err := c.Do(ctx, http.MethodPost, subsPath, req, idempotencyKey, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EnableSubscription starts delivery.
func (c *Client) EnableSubscription(ctx context.Context, id string) (*Subscription, error) {
	var out Subscription
	if _, err := c.Do(ctx, http.MethodPost, subsPath+"/"+url.PathEscape(id)+"/enable", nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteSubscription deletes a subscription for good.
func (c *Client) DeleteSubscription(ctx context.Context, id string) error {
	_, err := c.Do(ctx, http.MethodDelete, subsPath+"/"+url.PathEscape(id), nil, "", nil)
	return err
}

// SendTestEvent queues a signed test delivery (test host only). confirmationID is
// optional; without it WHCC uses the account's synthetic order.
func (c *Client) SendTestEvent(ctx context.Context, id, eventType, confirmationID string) error {
	body := map[string]any{"eventType": eventType}
	if confirmationID != "" {
		body["confirmationId"] = confirmationID
	}
	_, err := c.Do(ctx, http.MethodPost, subsPath+"/"+url.PathEscape(id)+"/test", body, "", nil)
	return err
}
