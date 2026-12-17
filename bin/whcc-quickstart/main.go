// Command whcc-quickstart runs WHCC's Quick Start against the TEST host, one
// function per step (see plugins/whcc/whccapi/steps.go):
//
//	1 list products  2 product detail  3 choose options (Catalog Explorer)
//	4 build + poll   5 calculate       6 submit (only with -submit)
//	7 read the submission once it settles
//
// The API key is read from WHCC_SANDBOX_API_KEY (environment or ./.env). It is
// sent only in the Authorization header. A missing key or a 401/403 stops the run.
// Every call is noted (method, path, status, IDs; no secrets) in -notes.
//
//	go run ./bin/whcc-quickstart                     # steps 1–5, prices a framed print
//	go run ./bin/whcc-quickstart -submit             # also submits to the test host
//	go run ./bin/whcc-quickstart -submit -idempotency-key <saved key>   # safe retry
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
)

func main() {
	var (
		product = flag.String("product", "framed-print", "catalog ref of a product with completion \"api\"")
		size    = flag.String("size", "8x10", "value for the product's size field")
		image   = flag.String("image", "https://whcc-platform-test-assets.s3.us-east-2.amazonaws.com/0dd4751480afa9ec95e01c04acdd376f_2509_3357.jpg", "https:// image URL WHCC can fetch (default: WHCC's public test photo)")
		notes   = flag.String("notes", "data/whcc-api-notes.log", "call-notes file (method, path, status, IDs only)")
		dotenv  = flag.String("dotenv", ".env", "optional .env file holding "+whccapi.KeyEnv)
		submit  = flag.Bool("submit", false, "submit the order to the TEST host after pricing it (explicit confirmation)")
		idemKey = flag.String("idempotency-key", "", "Idempotency-Key for the submit; reuse the printed one to retry safely")
		name    = flag.String("ship-name", "John Doe", "ship-to name (test host: nothing ships)")
		addr1   = flag.String("ship-addr1", "3005 Eagandale Place", "ship-to street")
		city    = flag.String("ship-city", "Eagan", "ship-to city")
		state   = flag.String("ship-state", "MN", "ship-to state")
		zip     = flag.String("ship-zip", "55121", "ship-to zip")
		country = flag.String("ship-country", "US", "ship-to country")
	)
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	c := whccapi.New(whccapi.LoadKey(*dotenv), whccapi.NewNotes(*notes))
	if !c.Configured() {
		fail(whccapi.ErrMissingKey)
	}
	fmt.Printf("WHCC test host: %s (key from %s; notes in %s)\n\n", whccapi.TestHost, whccapi.KeyEnv, *notes)

	// Step 1
	list, err := c.Step1ListProducts(ctx, "", "")
	check(err)
	ps, err := whccapi.FindProduct(list, *product)
	check(err)
	fmt.Printf("1. %d products; using %q (%s, completion %s)\n", len(list), ps.Ref, ps.Name, ps.Completion)
	if ps.Completion != "api" {
		fail(fmt.Errorf("%q needs the WHCC editor (completion %q); the Quick Start needs a completion \"api\" product", ps.Ref, ps.Completion))
	}

	// Step 2
	p, err := c.Step2GetProduct(ctx, ps)
	check(err)
	fmt.Printf("2. %d configuration fields\n", len(p.Configuration.Fields))

	// Step 3: let the Catalog Explorer fill defaults and check the choice.
	ex, err := c.Step3ChooseOptions(ctx, p, map[string]any{"size": *size}, 1)
	check(err)
	if !ex.CanCreate || ex.CreateItem == nil {
		fail(fmt.Errorf("explorer: %s (%s) invalid=%s issues=%s", ex.Status.State, ex.Status.Message, ex.Invalid, ex.Issues))
	}
	fmt.Printf("3. explorer: %s — %d selections\n", ex.Status.State, len(ex.CreateItem.Selections))

	// Step 4
	item := *ex.CreateItem
	item.Images = []whccapi.Image{{URL: *image}}
	built, err := c.Step4BuildProduct(ctx, p, []whccapi.CreateItem{item})
	check(err)
	polled, err := c.Step4Poll(ctx, built, whccapi.DefaultPoll)
	check(err)
	it := polled.Items[0]
	fmt.Printf("4. configured product %s: %s\n", it.ConfiguredProductID, it.Status)
	for _, s := range it.SelectionsSummary {
		fmt.Printf("     %s: %s\n", s.Name, s.Description)
	}
	if _, ok := polled.Actions["submit"]; !ok {
		fail(fmt.Errorf("item isn't ready (%s): %v", it.Status, it.ValidationSummary))
	}

	// Step 5
	req := whccapi.SubmissionRequest{
		Items: []whccapi.SubmissionItem{{ConfiguredProductID: it.ConfiguredProductID, Quantity: 1}},
		Shipping: &whccapi.Shipping{Priority: "dropship_lowest_cost", Address: &whccapi.Address{
			Name: *name, Addr1: *addr1, City: *city, State: *state, Zip: *zip, Country: *country}},
	}
	calc, err := c.Step5Calculate(ctx, req)
	check(err)
	fmt.Printf("5. calculate: valid=%v shipping=%s total=%s\n", calc.Validation.IsValidForSubmit, calc.ShippingPriority, calc.TotalPrice)
	if !*submit {
		fmt.Println("\nStopped before submitting. Run again with -submit to submit to the test host.")
		return
	}
	if !calc.Validation.IsValidForSubmit {
		fail(errors.New("calculate says the basket isn't valid for submit"))
	}

	// Step 6: the key is printed before sending so a timeout can be retried safely.
	key := *idemKey
	if key == "" {
		key = newKey()
	}
	fmt.Printf("6. submitting with Idempotency-Key %s (reuse it with -idempotency-key to retry)\n", key)
	submitAction := polled.Actions["submit"]
	sub, err := c.Step6Submit(ctx, &submitAction, req, key)
	check(err)
	fmt.Printf("   submission %s: %s\n", sub.ID, sub.Status)

	// Step 7: read it once it settles (a failure before any order sends no event).
	detail := sub.Actions["detail"]
	got, err := c.Step7ReadWhenSettled(ctx, &detail, sub.ID, []time.Duration{3 * time.Second, 10 * time.Second, 30 * time.Second})
	check(err)
	fmt.Printf("7. submission %s: %s\n", got.ID, got.Status)
	for _, o := range got.Orders {
		fmt.Printf("     order %s: %s %s\n", o.ConfirmationID, o.Status, strings.TrimSpace(string(o.Failure)))
	}
}

func newKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "hq-" + hex.EncodeToString(b)
}

func check(err error) {
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "stopped:", err)
	os.Exit(1)
}
