// Command whcc-tunnel receives WHCC order events on your own machine while you
// develop, through a tunnel such as a Cloudflare quick tunnel:
//
//	cloudflared tunnel --url http://localhost:8787          # prints https://….trycloudflare.com
//	go run ./bin/whcc-tunnel -public-url https://….trycloudflare.com
//
// It follows WHCC's Event Subscriptions rules (TEST host only):
//
//  1. It lists the account's subscriptions first.
//  2. It reuses one only if it points at this tunnel's handler URL, selects the
//     events the handler needs, uses payload version 2, and its signing secret is
//     available in the environment (WHCC_WEBHOOK_SIGNING_SECRET, for the
//     subscription named in WHCC_TUNNEL_SUBSCRIPTION_ID).
//  3. Otherwise it creates one, with a signing secret it generates and keeps in
//     memory only, and enables it.
//  4. It never creates or deletes a subscription per order.
//  5. On Ctrl-C it deletes the subscription only if this run created it.
//
// Every delivery is verified with WHCC-Signature before it is accepted. The API
// key and signing secret are never printed or written to the call notes.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/novapixel1010/family-holocron/plugins/whcc/whccapi"
)

const handlerPath = "/whcc/events"

func main() {
	var (
		publicURL = flag.String("public-url", "", "the tunnel's public https URL (required), e.g. https://abc.trycloudflare.com")
		listen    = flag.String("listen", "127.0.0.1:8787", "local address the tunnel forwards to")
		notes     = flag.String("notes", "data/whcc-api-notes.log", "call-notes file (method, path, status, IDs only)")
		dotenv    = flag.String("dotenv", ".env", "optional .env file holding "+whccapi.KeyEnv)
		sendTest  = flag.Bool("send-test", true, "ask WHCC to send a signed order.accepted test event once ready")
	)
	flag.Parse()
	u, err := url.Parse(strings.TrimRight(*publicURL, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		fail(errors.New("-public-url must be the tunnel's https:// address"))
	}
	callback := u.String() + handlerPath
	c := whccapi.New(whccapi.LoadKey(*dotenv), whccapi.NewNotes(*notes))
	if !c.Configured() {
		fail(whccapi.ErrMissingKey)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The handler starts first so the subscription never points at nothing.
	var secrets atomic.Value // []string
	secrets.Store(envSecrets())
	var verified atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+handlerPath, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err := whccapi.VerifySignature(r.Header.Get("WHCC-Signature"), body, secrets.Load().([]string), time.Now(), 5*time.Minute); err != nil {
			fmt.Println("  ✗ delivery rejected: signature doesn't verify")
			http.Error(w, "bad signature", http.StatusUnauthorized) // 4xx: terminal, not retried
			return
		}
		ev, err := whccapi.ParseEvent(body)
		if err != nil {
			http.Error(w, "not an event", http.StatusBadRequest)
			return
		}
		verified.Add(1)
		fmt.Printf("  ✓ %s for %s (sequence %s), signature verified\n", ev.EventType, ev.ConfirmationID, ev.SequenceNumber)
		w.WriteHeader(http.StatusNoContent)
	})
	ln, err := net.Listen("tcp", *listen)
	check(err)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	fmt.Printf("Handler listening on http://%s%s; WHCC will deliver to %s\n", *listen, handlerPath, callback)

	// 1–2. List first; reuse only a fitting subscription whose secret we hold.
	subs, err := c.ListSubscriptions(ctx)
	check(err)
	envSubID := strings.TrimSpace(os.Getenv("WHCC_TUNNEL_SUBSCRIPTION_ID"))
	reuse, why := whccapi.ChooseSubscription(subs, callback, func(id string) bool {
		return id == envSubID && len(envSecrets()) > 0
	})
	for _, w := range why {
		fmt.Println("  not reusing", w)
	}
	var sub *whccapi.Subscription
	created := false
	if reuse != nil {
		sub = reuse
		fmt.Printf("Reusing subscription %s (%s)\n", sub.ID, sub.Status)
		if sub.Status != "active" {
			sub, err = c.EnableSubscription(ctx, sub.ID)
			check(err)
		}
	} else {
		// 3. Create one with a secret held only in this process's memory.
		secret := newSecret()
		secrets.Store(append([]string{secret}, envSecrets()...))
		sub, err = c.CreateSubscription(ctx, whccapi.CreateSubscriptionRequest{
			Destination: whccapi.Destination{Type: "webhook", CallbackURI: callback, Version: whccapi.PayloadVersion},
			EventTypes:  whccapi.EventTypes, Description: "Family Holocron dev tunnel", SigningSecret: secret,
		}, "holocron-tunnel-"+newSecret()[:24])
		check(err)
		sub.SigningSecret = ""
		created = true
		fmt.Printf("Created subscription %s for this tunnel\n", sub.ID)
		sub, err = c.EnableSubscription(ctx, sub.ID)
		if err != nil {
			cleanup(c, sub.ID)
			fail(err)
		}
	}
	fmt.Printf("Subscription %s is %s\n", sub.ID, sub.Status)

	if *sendTest {
		if err := c.SendTestEvent(ctx, sub.ID, "order.accepted", ""); err != nil {
			fmt.Println("  test event not sent:", err)
		} else {
			fmt.Println("Asked WHCC for a signed order.accepted test event; waiting for it…")
		}
	}
	fmt.Println("Press Ctrl-C to stop.")
	<-ctx.Done()
	fmt.Printf("\nStopping (%d verified deliveries).\n", verified.Load())
	_ = srv.Shutdown(context.Background())
	// 5. Delete only the subscription this run created for the tunnel.
	if created {
		cleanup(c, sub.ID)
	} else {
		fmt.Printf("Kept subscription %s: this run didn't create it.\n", sub.ID)
	}
}

func cleanup(c *whccapi.Client, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.DeleteSubscription(ctx, id); err != nil {
		fmt.Println("Couldn't delete subscription", id, "—", err, "(delete it before reusing the account's events)")
		return
	}
	fmt.Println("Deleted the tunnel's subscription", id)
}

func envSecrets() []string {
	var out []string
	for _, s := range strings.Split(os.Getenv("WHCC_WEBHOOK_SIGNING_SECRET"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// newSecret returns 32 random bytes as unpadded base64url (43 characters), the
// same shape WHCC generates.
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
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
