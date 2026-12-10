package intune

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/graalsystems/trica/internal/collect"
)

// The fixtures are SYNTHESISED, as testdata/README.md says: nothing in them
// was observed on a tenant.
//
//go:embed testdata
var fixtures embed.FS

// Fixture sets.
const (
	// SetSynthesised is a contoso.example estate: managed laptops, a desktop,
	// phones and a tablet over two pages, a personal phone, a device with a
	// placeholder serial, an Entra-only device.
	SetSynthesised = "synthesised"
)

// What the fake accepts.
const (
	FakeTenant   = "00000000-0000-4000-8000-0000000000a1"
	FakeClientID = "00000000-0000-4000-8000-0000000000b2"
	FakeSecret   = "fake-client-secret-0000~not-real" //nolint:gosec // G101: the fixed secret of an in-process fake, not a credential
	FakeToken    = "fake-access-token-0000-not-real"  //nolint:gosec // G101: the fixed token of an in-process fake
)

// FakeRequest is one request the fake received. Neither the secret nor the
// token is kept: only whether the token was the right one.
type FakeRequest struct {
	Method    string
	Path      string
	Query     string
	TokenOK   bool
	HasSecret bool // the secret was in the URL or in a header: always a bug
}

// FakeIntune is an in-process Microsoft identity platform and Graph, serving
// the fixtures of one set over TLS (httptest's certificate: targets use
// tls.insecure). One server answers both the token endpoint and Graph, so
// login_address and address are the same URL. Failure knobs may be called at
// any time, from any goroutine.
type FakeIntune struct {
	server *httptest.Server
	secret string // path of the file holding the client secret
	set    string

	mu         sync.Mutex
	requests   []FakeRequest
	throttle   map[string]int // path -> how many next requests get 429
	retryAfter string
	status     map[string]int    // path -> forced status
	body       map[string]string // path -> forced body
	nextLink   map[string]string // path -> forced @odata.nextLink of the first page
	badSecret  bool
}

// NewFake starts a fake serving the fixtures of set.
func NewFake(set string) (*FakeIntune, error) {
	if _, err := fs.Stat(fixtures, "testdata/"+set); err != nil {
		return nil, fmt.Errorf("intune fake: no fixtures for set %q", set)
	}
	dir, err := os.MkdirTemp("", "intune-fake-")
	if err != nil {
		return nil, err
	}
	secret := filepath.Join(dir, "client-secret")
	if err := os.WriteFile(secret, []byte(FakeSecret+"\n"), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	f := &FakeIntune{set: set, secret: secret, throttle: map[string]int{}, status: map[string]int{}, body: map[string]string{}, nextLink: map[string]string{}}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	return f, nil
}

// Close stops the server and removes the secret file.
func (f *FakeIntune) Close() {
	f.server.Close()
	_ = os.RemoveAll(filepath.Dir(f.secret))
}

// URL is the base URL of the fake.
func (f *FakeIntune) URL() string { return f.server.URL }

// Target returns a collect.Target aimed at the fake. options overrides or
// adds to the default options (tenant_id, client_id, login_address).
func (f *FakeIntune) Target(name string, options map[string]any) collect.Target {
	opts := map[string]any{"tenant_id": FakeTenant, "client_id": FakeClientID, "login_address": f.server.URL}
	for k, v := range options {
		opts[k] = v
	}
	var n yaml.Node
	if err := n.Encode(opts); err != nil {
		panic(err)
	}
	return collect.Target{
		Kind:     Kind,
		Name:     name,
		Address:  f.server.URL,
		Password: collect.Secret("file:" + f.secret),
		TLS:      collect.TLS{Insecure: true},
		Timeout:  10 * time.Second,
		Options:  n,
	}
}

// Requests returns what the fake received, in order.
func (f *FakeIntune) Requests() []FakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FakeRequest(nil), f.requests...)
}

// Throttle makes the next n requests to path (without the query) answer 429
// with the given Retry-After (seconds, or "" for none).
func (f *FakeIntune) Throttle(p string, n int, retryAfter string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.throttle[p], f.retryAfter = n, retryAfter
}

// Status forces the answer status of path; 0 restores it.
func (f *FakeIntune) Status(p string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if code == 0 {
		delete(f.status, p)
		return
	}
	f.status[p] = code
}

// Body forces the answer body of path (status 200); "" restores it.
func (f *FakeIntune) Body(p, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if body == "" {
		delete(f.body, p)
		return
	}
	f.body[p] = body
}

// RejectSecret makes the token endpoint refuse the secret (AADSTS7000215).
func (f *FakeIntune) RejectSecret() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.badSecret = true
}

func (f *FakeIntune) record(r *http.Request, tokenOK bool) {
	leaked := strings.Contains(r.URL.String(), FakeSecret) || strings.Contains(r.Header.Get("Authorization"), FakeSecret)
	f.requests = append(f.requests, FakeRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, TokenOK: tokenOK, HasSecret: leaked})
}

func (f *FakeIntune) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPost && r.URL.Path == "/"+FakeTenant+"/oauth2/v2.0/token" {
		f.record(r, false)
		f.token(w, r)
		return
	}
	tokenOK := r.Header.Get("Authorization") == "Bearer "+FakeToken
	f.record(r, tokenOK)
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !tokenOK {
		writeJSON(w, http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken","message":"Access token is empty."}}`)
		return
	}
	p := r.URL.Path
	if n := f.throttle[p]; n > 0 {
		f.throttle[p] = n - 1
		if f.retryAfter != "" {
			w.Header().Set("Retry-After", f.retryAfter)
		}
		writeJSON(w, http.StatusTooManyRequests, `{"error":{"code":"TooManyRequests","message":"Please retry again later."}}`)
		return
	}
	if code, ok := f.status[p]; ok {
		writeJSON(w, code, `{"error":{"code":"Forbidden","message":"Insufficient privileges SECRET-BODY-MARKER"}}`)
		return
	}
	if b, ok := f.body[p]; ok {
		writeJSON(w, http.StatusOK, strings.ReplaceAll(b, "{{BASE}}", f.server.URL))
		return
	}
	name := strings.TrimPrefix(p, "/")
	if tok := r.URL.Query().Get("$skiptoken"); tok != "" {
		name += "." + tok
	}
	data, err := fixtures.ReadFile(path.Join("testdata", f.set, name+".json"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, `{"error":{"code":"ResourceNotFound","message":"Resource not found."}}`)
		return
	}
	writeJSON(w, http.StatusOK, strings.ReplaceAll(string(data), "{{BASE}}", f.server.URL))
}

func (f *FakeIntune) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	ok := !f.badSecret && r.PostForm.Get("client_secret") == FakeSecret && r.PostForm.Get("client_id") == FakeClientID &&
		r.PostForm.Get("grant_type") == "client_credentials" && r.PostForm.Get("scope") == graphScope
	if !ok {
		writeJSON(w, http.StatusUnauthorized, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided. Trace ID: 00000000-0000-4000-8000-00000000dead SECRET-BODY-MARKER","error_codes":[7000215]}`)
		return
	}
	writeJSON(w, http.StatusOK, `{"token_type":"Bearer","expires_in":3599,"access_token":"`+FakeToken+`"}`)
}

func writeJSON(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(code)
	_, _ = w.Write([]byte(body)) //nolint:gosec // G705: a fixture of an in-process fake, not user input
}
