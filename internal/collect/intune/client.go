package intune

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxBody bounds one response; a page of 999 devices stays far below it.
const maxBody = 32 << 20

// maxPages bounds the pages followed for one list: a server that never stops
// returning a next link must not keep a run alive.
const maxPages = 500

// maxAttempts is how many times one GET is tried: the first and two retries.
const maxAttempts = 3

// maxWait bounds one wait between two attempts, whatever Retry-After says.
const maxWait = 60 * time.Second

// graphScope is the audience of the token: Graph, with the permissions the
// application was granted (client credentials have no other scope).
const graphScope = "https://graph.microsoft.com/.default"

// Application permissions a refusal names, one per endpoint.
const (
	permManagedDevices = "DeviceManagementManagedDevices.Read.All"
	permDevices        = "Device.Read.All"
)

// errKind classifies a failed request: the collector reacts differently to each.
type errKind int

const (
	errTransport   errKind = iota
	errAuth                // 401: the token is not accepted
	errForbidden           // 403: the application lacks the permission
	errRateLimited         // 429 or 503 that did not end within the attempts or the deadline
	errServer              // any other non-2xx status
	errMalformed           // the body is not what Graph answers
	errToken               // the token endpoint refused the credentials
)

// requestError is the error of one call. It carries a status, a permission
// name and a classification, never the secret, the token, a header or a body.
type requestError struct {
	Kind   errKind
	Path   string
	Status int
	Perm   string // the Application permission a 401 or 403 is about
	Msg    string
	Err    error
}

func (e *requestError) Error() string {
	var b strings.Builder
	b.WriteString(e.Path + ": ")
	switch e.Kind {
	case errTransport:
		b.WriteString("transport error")
	case errAuth:
		b.WriteString("authentication refused (HTTP 401): Microsoft Graph did not accept the token")
	case errForbidden:
		b.WriteString("forbidden (HTTP 403): grant the application the Application permission " + e.Perm + " and give admin consent")
	case errRateLimited:
		fmt.Fprintf(&b, "throttled (HTTP %d) and still throttled after %d attempts or the run's deadline", e.Status, maxAttempts)
	case errServer:
		fmt.Fprintf(&b, "HTTP %d", e.Status)
	case errMalformed:
		b.WriteString("malformed response")
	case errToken:
		fmt.Fprintf(&b, "the token request was refused (HTTP %d): check tenant_id, client_id and the client secret", e.Status)
	}
	if e.Msg != "" {
		b.WriteString(": " + e.Msg)
	}
	if e.Err != nil {
		b.WriteString(": " + e.Err.Error())
	}
	return b.String()
}

func (e *requestError) Unwrap() error { return e.Err }

// client performs the calls of one run. It has two methods that touch the
// network: one POST, to the token endpoint, and GET, for Graph. Nothing is
// ever written to the tenant. The token lives in this struct, for the run.
type client struct {
	hc     *http.Client
	graph  *url.URL
	login  *url.URL
	tenant string
	id     string
	secret string
	token  string
	sleep  func(ctx context.Context, d time.Duration) error
	now    func() time.Time
}

// newClient copies hc to refuse redirects: the secret and the token must not
// follow a redirect to another origin.
func newClient(hc *http.Client, graph, login *url.URL, tenant, clientID, secret string) *client {
	cp := *hc
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{hc: &cp, graph: graph, login: login, tenant: tenant, id: clientID, secret: secret, sleep: sleepCtx, now: time.Now}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var oauthCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

// authenticate obtains the token (OAuth 2.0 client credentials). The secret
// is in the POST body only. An error carries the OAuth error code and the AAD
// error numbers, which name the mistake (AADSTS7000215: wrong secret), never
// the description, which echoes trace and correlation ids.
func (c *client) authenticate(ctx context.Context) error {
	endpoint := "/" + url.PathEscape(c.tenant) + "/oauth2/v2.0/token"
	fail := func(k errKind, status int, msg string, err error) error {
		return &requestError{Kind: k, Path: "POST " + endpoint, Status: status, Msg: msg, Err: err}
	}
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {c.id},
		"client_secret": {c.secret},
		"scope":         {graphScope},
	}
	u := c.login.JoinPath(endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return fail(errTransport, 0, "", c.scrub(err))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fail(errTransport, 0, "", c.scrub(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return fail(errTransport, 0, "", c.scrub(err))
	}
	var tr struct {
		AccessToken str   `json:"access_token"`
		TokenType   str   `json:"token_type"`
		Error       str   `json:"error"`
		ErrorCodes  []int `json:"error_codes"`
	}
	_ = json.Unmarshal(body, &tr)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var parts []string
		if oauthCode.MatchString(string(tr.Error)) {
			parts = append(parts, string(tr.Error))
		}
		for i, n := range tr.ErrorCodes {
			if i == 3 {
				break
			}
			parts = append(parts, "AADSTS"+strconv.Itoa(n))
		}
		return fail(errToken, resp.StatusCode, strings.Join(parts, " "), nil)
	}
	if tr.AccessToken == "" || (tr.TokenType != "" && !strings.EqualFold(string(tr.TokenType), "bearer")) {
		return fail(errMalformed, resp.StatusCode, "the token endpoint answered without a bearer token", nil)
	}
	c.token = string(tr.AccessToken)
	return nil
}

// retryAfter reads a Retry-After header: seconds or an HTTP date.
func (c *client) retryAfter(h string) (time.Duration, bool) {
	h = strings.TrimSpace(h)
	if n, err := strconv.Atoi(h); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, true
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(0, t.Sub(c.now())), true
	}
	return 0, false
}

// do performs one GET of a Graph URL, retrying 429, 503 and 504 within the
// context's deadline, and returns the body of a 2xx answer.
func (c *client) do(ctx context.Context, u *url.URL, perm string) ([]byte, error) {
	path := u.Path
	fail := func(k errKind, status int, msg string, err error) error {
		return &requestError{Kind: k, Path: "GET " + path, Status: status, Perm: perm, Msg: msg, Err: err}
	}
	var lastStatus int
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, fail(errTransport, 0, "", c.scrub(err))
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")
		resp, err := c.hc.Do(req)
		if err != nil {
			return nil, fail(errTransport, 0, "", c.scrub(err))
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusServiceUnavailable, resp.StatusCode == http.StatusGatewayTimeout:
			lastStatus = resp.StatusCode
			if attempt >= maxAttempts {
				return nil, fail(errRateLimited, lastStatus, "", nil)
			}
			wait, ok := c.retryAfter(resp.Header.Get("Retry-After"))
			if !ok {
				wait = time.Duration(1<<(attempt-1)) * time.Second
			}
			if dl, has := ctx.Deadline(); wait > maxWait || (has && c.now().Add(wait).After(dl)) {
				return nil, fail(errRateLimited, lastStatus, "Retry-After exceeds the run's deadline", nil)
			}
			if err := c.sleep(ctx, wait); err != nil {
				return nil, fail(errTransport, 0, "", c.scrub(err))
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			return nil, fail(errAuth, resp.StatusCode, "", nil)
		case resp.StatusCode == http.StatusForbidden:
			return nil, fail(errForbidden, resp.StatusCode, "", nil)
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return nil, fail(errServer, resp.StatusCode, "", nil)
		}
		if rerr != nil {
			return nil, fail(errTransport, 0, "", c.scrub(rerr))
		}
		if len(body) > maxBody {
			return nil, fail(errMalformed, 0, "response too large", nil)
		}
		return body, nil
	}
}

// sameOrigin reports whether next is on the origin of base (scheme and host
// with its port) and under /v1.0/: an @odata.nextLink is followed with the
// bearer token, so a link anywhere else is refused.
func sameOrigin(base, next *url.URL) bool {
	return next.Scheme == base.Scheme && strings.EqualFold(next.Host, base.Host) &&
		next.User == nil && strings.HasPrefix(next.Path, "/v1.0/") && !strings.Contains(next.Path, "..")
}

// list reads every page of a collection, following @odata.nextLink, and hands
// each page's value array to each. A link to another origin, a link seen
// twice or more than maxPages pages end the call with an error.
func (c *client) list(ctx context.Context, endpoint string, q url.Values, perm string, each func(json.RawMessage) error) error {
	u := c.graph.JoinPath(endpoint)
	u.RawQuery = q.Encode()
	seen := map[string]bool{}
	for n := 0; ; n++ {
		malformed := func(msg string, err error) error {
			return &requestError{Kind: errMalformed, Path: "GET " + endpoint, Msg: msg, Err: err}
		}
		if n >= maxPages {
			return malformed(fmt.Sprintf("more than %d pages", maxPages), nil)
		}
		body, err := c.do(ctx, u, perm)
		if err != nil {
			return err
		}
		var pg page
		if err := json.Unmarshal(body, &pg); err != nil {
			return malformed("", c.scrub(err))
		}
		if err := each(pg.Value); err != nil {
			return malformed("", c.scrub(err))
		}
		if pg.NextLink == "" {
			return nil
		}
		next, err := url.Parse(string(pg.NextLink))
		if err != nil || !sameOrigin(c.graph, next) {
			return malformed("@odata.nextLink points outside the Graph address: refused", nil)
		}
		if seen[next.String()] {
			return malformed("the same @odata.nextLink came back: the server is not paging", nil)
		}
		seen[next.String()] = true
		u = next
	}
}

// listAll decodes every page of endpoint into one slice.
func listAll[T any](ctx context.Context, c *client, endpoint string, q url.Values, perm string) ([]T, error) {
	var out []T
	err := c.list(ctx, endpoint, q, perm, func(v json.RawMessage) error {
		if len(v) == 0 || string(v) == "null" {
			return nil
		}
		var pg []T
		if err := json.Unmarshal(v, &pg); err != nil {
			return err
		}
		out = append(out, pg...)
		return nil
	})
	return out, err
}

// scrub removes the URL from a transport error (it could echo a query) and
// the secret and the token from any text that might carry them.
func (c *client) scrub(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	msg := err.Error()
	for _, s := range []string{c.secret, c.token} {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[redacted]")
		}
	}
	if msg != err.Error() {
		return errors.New(msg)
	}
	return err
}
