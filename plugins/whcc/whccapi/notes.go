package whccapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Notes appends one line per WHCC call to a file:
//
//	2026-12-17T07:00:00Z POST /v1/commerce/submissions 202 ids=id:abc123
//
// Only the method, path, status and the IDs found in the response are written.
// Headers, request and response bodies, the API key and signing secrets never are:
// collectIDs only reads the identifier fields listed in idFields.
type Notes struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
}

// NewNotes writes to path (created on first write). A nil *Notes records nothing.
func NewNotes(path string) *Notes { return &Notes{path: path, now: time.Now} }

// Path is the notes file location.
func (n *Notes) Path() string {
	if n == nil {
		return ""
	}
	return n.path
}

// Record appends one line. Errors writing the file are ignored: notes must never
// break a call.
func (n *Notes) Record(method, path string, status int, ids []string) {
	if n == nil || n.path == "" {
		return
	}
	line := fmt.Sprintf("%s %s %s %d", n.now().UTC().Format(time.RFC3339), method, path, status)
	if len(ids) > 0 {
		line += " ids=" + strings.Join(ids, ",")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(n.path), 0o750)
	f, err := os.OpenFile(n.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

// idFields are the response fields that carry identifiers worth noting.
// signingSecret, tokens and URLs are deliberately absent.
var idFields = map[string]bool{
	"id": true, "configuredProductId": true, "confirmationId": true, "submissionId": true,
	"subscriptionId": true, "notifyUid": true, "orderNumber": true,
}

// skipSubtree holds keys whose contents carry option or message ids (size values,
// validation codes, shipping options), not resource IDs.
var skipSubtree = map[string]bool{
	"configuration": true, "values": true, "selectionsSummary": true, "validationSummary": true,
	"options": true, "fields": true, "guidance": true, "totalPrice": true, "required": true,
	"optional": true, "invalid": true, "categories": true, "createItem": true,
}

// collectIDs walks a JSON body and returns "field:value" for identifier fields,
// de-duplicated and sorted. Values that aren't strings or numbers are skipped.
func collectIDs(raw []byte) []string {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, val := range t {
				if skipSubtree[k] {
					continue
				}
				if idFields[k] {
					switch s := val.(type) {
					case string:
						if s != "" && len(s) <= 128 {
							seen[k+":"+s] = true
						}
					case float64:
						seen[fmt.Sprintf("%s:%.0f", k, s)] = true
					}
				}
				walk(val)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
