package intune

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/graalsystems/trica/internal/collect"
)

func newTestClient(t *testing.T, f *FakeIntune) (*client, *[]time.Duration) {
	t.Helper()
	tg := f.Target("x", nil)
	hc, err := tg.HTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse(f.URL())
	c := newClient(hc, base, base, FakeTenant, FakeClientID, FakeSecret)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if err := c.authenticate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c, &waits
}

func TestRetryHonoursRetryAfterAndIsBounded(t *testing.T) {
	f := newFake(t)
	c, waits := newTestClient(t, f)
	u, _ := url.Parse(f.URL() + "/v1.0/devices")

	f.Throttle("/v1.0/devices", 1, "7")
	if _, err := c.do(context.Background(), u, permDevices); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Errorf("waits %v, want [7s]", *waits)
	}

	// Without Retry-After: exponential backoff; always throttled: gives up
	// after maxAttempts, with a classified error.
	*waits = nil
	f.Throttle("/v1.0/devices", 100, "")
	_, err := c.do(context.Background(), u, permDevices)
	var re *requestError
	if !errors.As(err, &re) || re.Kind != errRateLimited {
		t.Fatalf("err %v", err)
	}
	if len(*waits) != maxAttempts-1 || (*waits)[0] != time.Second || (*waits)[1] != 2*time.Second {
		t.Errorf("waits %v", *waits)
	}
}

func TestRetryAfterBeyondTheDeadlineFailsAtOnce(t *testing.T) {
	f := newFake(t)
	c, waits := newTestClient(t, f)
	u, _ := url.Parse(f.URL() + "/v1.0/devices")
	f.Throttle("/v1.0/devices", 100, "120")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := c.do(ctx, u, permDevices)
	var re *requestError
	if !errors.As(err, &re) || re.Kind != errRateLimited || len(*waits) != 0 {
		t.Fatalf("err %v, waits %v", err, *waits)
	}
	// Within the cap but beyond a short deadline.
	f.Throttle("/v1.0/devices", 100, "30")
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if _, err := c.do(ctx2, u, permDevices); err == nil || len(*waits) != 0 {
		t.Fatalf("err %v, waits %v", err, *waits)
	}
}

func TestRetryAfterAsDateAndGarbage(t *testing.T) {
	c := &client{now: func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }}
	if d, ok := c.retryAfter("Thu, 10 Dec 2026 12:00:09 GMT"); !ok || d != 9*time.Second {
		t.Errorf("%v %v", d, ok)
	}
	if d, ok := c.retryAfter("Thu, 10 Dec 2026 11:00:00 GMT"); !ok || d != 0 {
		t.Errorf("%v %v", d, ok)
	}
	if _, ok := c.retryAfter("soon"); ok {
		t.Error("garbage accepted")
	}
}

func TestNextLinkGuard(t *testing.T) {
	base, _ := url.Parse("https://graph.example")
	for next, want := range map[string]bool{
		"https://graph.example/v1.0/devices?$skiptoken=a": true,
		"https://GRAPH.example/v1.0/devices?$skiptoken=a": true,
		"https://evil.example/v1.0/devices?$skiptoken=a":  false,
		"https://graph.example:8443/v1.0/devices":         false,
		"http://graph.example/v1.0/devices":               false,
		"https://graph.example.evil.example/v1.0/devices": false,
		"https://user@graph.example/v1.0/devices":         false,
		"https://graph.example/other":                     false,
		"https://graph.example/v1.0/../beta/devices":      false,
	} {
		u, err := url.Parse(next)
		if err != nil {
			t.Fatal(err)
		}
		if got := sameOrigin(base, u); got != want {
			t.Errorf("sameOrigin(%s) = %v, want %v", next, got, want)
		}
	}
}

func TestNextLinkToAnotherHostIsRefusedAndNeverFollowed(t *testing.T) {
	f := newFake(t)
	f.Body("/v1.0/deviceManagement/managedDevices", `{"value":[],"@odata.nextLink":"https://evil.example/v1.0/deviceManagement/managedDevices?$skiptoken=x"}`)
	b := runTarget(t, f.Target("contoso", nil))
	if b.Health.OK || !strings.Contains(b.Health.Error, "outside the Graph address") {
		t.Fatalf("health %+v", b.Health)
	}
	if strings.Contains(b.Health.Error, "evil.example") {
		t.Error("the foreign URL is echoed")
	}
}

func TestPagingLoopsAreErrors(t *testing.T) {
	f := newFake(t)
	f.Body("/v1.0/deviceManagement/managedDevices", `{"value":[],"@odata.nextLink":"{{BASE}}/v1.0/deviceManagement/managedDevices?$skiptoken=again"}`)
	f.Body("/v1.0/deviceManagement/managedDevices.again", "") // no effect: the body override is per path
	b := runTarget(t, f.Target("contoso", nil))
	if b.Health.OK || !strings.Contains(b.Health.Error, "not paging") {
		t.Fatalf("health %+v", b.Health)
	}
}

func TestMalformedAnswers(t *testing.T) {
	for name, body := range map[string]string{"not json": "<html>", "value is not an array": `{"value":{"a":1}}`} {
		f := newFake(t)
		f.Body("/v1.0/deviceManagement/managedDevices", body)
		b := runTarget(t, f.Target("contoso", nil))
		if b.Health.OK || !strings.Contains(b.Health.Error, "malformed") {
			t.Errorf("%s: health %+v", name, b.Health)
		}
		if strings.Contains(b.Health.Error, "<html>") {
			t.Errorf("%s: the body reached the error", name)
		}
	}
}

func TestServerErrorAndMissingTokenEndpoint(t *testing.T) {
	f := newFake(t)
	f.Status("/v1.0/deviceManagement/managedDevices", 500)
	if b := runTarget(t, f.Target("contoso", nil)); b.Health.OK || !strings.Contains(b.Health.Error, "HTTP 500") {
		t.Errorf("health %+v", b.Health)
	}
	// A tenant the fake does not know: the token path 404s.
	f2 := newFake(t)
	tg := f2.Target("contoso", map[string]any{"tenant_id": "other.example"})
	b := runTarget(t, tg)
	if b.Health.OK || !strings.Contains(b.Health.Error, "token request was refused") {
		t.Errorf("health %+v", b.Health)
	}
}

func TestScrubRemovesSecretAndToken(t *testing.T) {
	c := &client{secret: "S3CR3T-VALUE", token: "TOK-VALUE"}
	got := c.scrub(errors.New("dial: S3CR3T-VALUE and TOK-VALUE")).Error()
	if strings.Contains(got, "S3CR3T") || strings.Contains(got, "TOK-VALUE") {
		t.Errorf("%s", got)
	}
}

func opts(t *testing.T, m map[string]any) collect.Target {
	t.Helper()
	var n yaml.Node
	if err := n.Encode(m); err != nil {
		t.Fatal(err)
	}
	return collect.Target{Kind: Kind, Name: "t", Password: "env:X", Options: n}
}

func TestOptionValidation(t *testing.T) {
	good := map[string]any{"tenant_id": FakeTenant, "client_id": FakeClientID}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	for name, tc := range map[string]struct {
		m       map[string]any
		mutate  func(*collect.Target)
		wantErr string
	}{
		"ok":                     {m: good},
		"ok domain":              {m: with("tenant_id", "contoso.example")},
		"ok page size":           {m: with("page_size", 999)},
		"no tenant":              {m: map[string]any{"client_id": FakeClientID}, wantErr: "tenant_id"},
		"tenant with path":       {m: with("tenant_id", "x/../y"), wantErr: "tenant_id"},
		"tenant single":          {m: with("tenant_id", "contoso"), wantErr: "tenant_id"},
		"no client":              {m: map[string]any{"tenant_id": FakeTenant}, wantErr: "client_id"},
		"client not guid":        {m: with("client_id", "my-app"), wantErr: "client_id"},
		"page size 0 -> default": {m: with("page_size", 0)},
		"page size big":          {m: with("page_size", 1000), wantErr: "page_size"},
		"page size neg":          {m: with("page_size", -1), wantErr: "page_size"},
		"unknown option":         {m: with("tennant_id", "x"), wantErr: "tennant_id"},
		"http login":             {m: with("login_address", "http://login.example"), wantErr: "https"},
		"login with path":        {m: with("login_address", "https://login.example/tenant"), wantErr: "bare https origin"},
		"http address":           {m: good, mutate: func(t *collect.Target) { t.Address = "http://graph.example" }, wantErr: "https"},
		"address query":          {m: good, mutate: func(t *collect.Target) { t.Address = "https://graph.example?x=1" }, wantErr: "bare https origin"},
		"address creds":          {m: good, mutate: func(t *collect.Target) { t.Address = "https://u:p@graph.example" }, wantErr: "bare https origin"},
		"sovereign address":      {m: good, mutate: func(t *collect.Target) { t.Address = "graph.microsoft.us" }},
		"no secret":              {m: good, mutate: func(t *collect.Target) { t.Password = "" }, wantErr: "password"},
	} {
		tg := opts(t, tc.m)
		if tc.mutate != nil {
			tc.mutate(&tg)
		}
		_, err := New(tg)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: err %v, want %q", name, err, tc.wantErr)
		}
	}
}
