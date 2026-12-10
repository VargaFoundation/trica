// Package intune collects the hardware of a company's people (laptops,
// desktops, phones and tablets) from Microsoft Intune and Microsoft Entra ID
// through Microsoft Graph, read-only (ADR 0073).
//
// It authenticates with OAuth 2.0 client credentials (an Entra application
// with Application permissions, admin-consented), then issues GET requests to
// /v1.0/deviceManagement/managedDevices and, with options.entra_devices,
// /v1.0/devices. Nothing is ever written to the tenant. The token is kept for
// the run only; the secret, the token and response bodies appear in no error,
// log or batch. The decode structs of types.go leave out what identifies a
// person's phone (IMEI, phone number, MAC addresses). See README.md.
package intune

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/graalsystems/trica/internal/collect"
	"github.com/graalsystems/trica/internal/schema"
	"github.com/graalsystems/trica/pkg/sdk"
)

// Kind is the collector family and the Target.Kind value that selects it.
const Kind = "intune"

// Defaults and bounds.
const (
	DefaultAddress      = "https://graph.microsoft.com"
	DefaultLoginAddress = "https://login.microsoftonline.com"
	DefaultPageSize     = 200
	MaxPageSize         = 999
)

// Descriptor is what the module says about itself (ADR 0055).
var Descriptor = collect.Descriptor{
	Kind:       Kind,
	Title:      "Microsoft Intune and Entra ID",
	Vendors:    []string{"Microsoft"},
	Protocol:   "Microsoft Graph v1.0: JSON over HTTPS, OAuth 2.0 client credentials (login.microsoftonline.com)",
	Summary:    schema.Label{EN: "The laptops, desktops, phones and tablets of the company, from Microsoft Intune (and, optionally, Microsoft Entra ID): model, operating system, compliance, ownership, encryption, last check-in and the person who uses each, read-only through Microsoft Graph.", FR: "Les ordinateurs portables, postes fixes, téléphones et tablettes de l'entreprise, depuis Microsoft Intune (et, en option, Microsoft Entra ID) : modèle, système, conformité, propriété, chiffrement, dernière synchronisation et la personne qui s'en sert, en lecture seule par Microsoft Graph."},
	Deployment: collect.DeploymentTarget,
	Collects:   []string{"device", "person"},
	ReadOnly:   "One POST, to the token endpoint (OAuth 2.0 client credentials: it creates a token, not data), then GET only: /v1.0/deviceManagement/managedDevices and, with options.entra_devices, /v1.0/devices. The application is granted read-only Application permissions (DeviceManagementManagedDevices.Read.All, Device.Read.All); redirects are never followed and an @odata.nextLink to another host is refused, so the token cannot leave the configured address.",
	Address:    "Empty for https://graph.microsoft.com, or the https base URL of Microsoft Graph (a sovereign cloud: https://graph.microsoft.us).",
	Username:   collect.Credential{Use: collect.UseUnused},
	Secret:     collect.Credential{Use: collect.UseRequired, Meaning: "Reference (file: or env:) to the client secret of the Entra application"},
	Options:    Options{},
	Tested:     []string{"Microsoft Graph v1.0 managedDevice and device resources, as documented in December 2026 (synthesised, never run against a tenant)"},
	Evidence:   collect.EvidenceSynthesised,
	Docs:       "internal/collect/intune/README.md",
}

func init() { collect.Register(Descriptor, New) }

// Options are the collector-specific settings (target.options).
type Options struct {
	TenantID     string `yaml:"tenant_id" doc:"Required. The Entra tenant: its directory (tenant) id, a GUID, or one of its domain names (contoso.example)."`
	ClientID     string `yaml:"client_id" doc:"Required. The application (client) id, a GUID, of the Entra app registration whose client secret is the target's password."`
	LoginAddress string `yaml:"login_address" default:"https://login.microsoftonline.com" doc:"The https base URL of the identity platform that issues the token: change it for a sovereign cloud (https://login.microsoftonline.us) or a test."`
	EntraDevices bool   `yaml:"entra_devices" default:"false" doc:"Also read the devices registered in Microsoft Entra ID (/v1.0/devices, permission Device.Read.All): the ones Intune does not manage appear too, and a managed device is one object whichever view reports it."`
	PageSize     int    `yaml:"page_size" default:"200" doc:"Items asked per Graph page, from 1 to 999."`
}

var (
	guidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	domainPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+$`)
)

type collector struct {
	t      collect.Target
	opts   Options
	graph  *url.URL
	login  *url.URL
	pageSz int
}

// New builds an Intune collector for t. It checks everything that can be
// checked without a network: address, options, TLS settings.
func New(t collect.Target) (sdk.Collector, error) {
	var opts Options
	if err := t.DecodeOptions(&opts); err != nil {
		return nil, err
	}
	opts.TenantID = strings.TrimSpace(opts.TenantID)
	opts.ClientID = strings.TrimSpace(opts.ClientID)
	if !guidPattern.MatchString(opts.TenantID) && !domainPattern.MatchString(opts.TenantID) {
		return nil, fmt.Errorf("target %s: options.tenant_id %q is not a tenant id (GUID) or a domain name", t.Source(), opts.TenantID)
	}
	if !guidPattern.MatchString(opts.ClientID) {
		return nil, fmt.Errorf("target %s: options.client_id %q is not an application (client) id (GUID)", t.Source(), opts.ClientID)
	}
	graph, err := httpsBase(t, "address", t.Address, DefaultAddress)
	if err != nil {
		return nil, err
	}
	login, err := httpsBase(t, "options.login_address", opts.LoginAddress, DefaultLoginAddress)
	if err != nil {
		return nil, err
	}
	size := opts.PageSize
	switch {
	case size == 0:
		size = DefaultPageSize
	case size < 1 || size > MaxPageSize:
		return nil, fmt.Errorf("target %s: options.page_size %d is not between 1 and %d", t.Source(), opts.PageSize, MaxPageSize)
	}
	if t.Password == "" {
		return nil, fmt.Errorf("target %s: password: the reference to the client secret is required (file:... or env:...)", t.Source())
	}
	if _, err := t.HTTPClient(); err != nil {
		return nil, err
	}
	return &collector{t: t, opts: opts, graph: graph, login: login, pageSz: size}, nil
}

// httpsBase parses a base URL: https only (the secret and the token travel in
// it), no credentials, no query, no path (the paths are the collector's).
func httpsBase(t collect.Target, what, v, def string) (*url.URL, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		v = def
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("target %s: invalid %s %q", t.Source(), what, v)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("target %s: %s must be https (the client secret and the token are sent in it), got %q", t.Source(), what, u.Scheme)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return nil, fmt.Errorf("target %s: %s must be a bare https origin without credentials, path or query", t.Source(), what)
	}
	return &url.URL{Scheme: "https", Host: u.Host}, nil
}

// Kind implements sdk.Collector.
func (c *collector) Kind() string { return Kind }

// Endpoints the collector reads, and nothing else.
const (
	epManaged = "/v1.0/deviceManagement/managedDevices"
	epEntra   = "/v1.0/devices"
)

// The fields asked of Graph, the ones the mapping reads. physicalMemoryInBytes
// is documented as returned on request with $select; it is the one field to
// confirm against a tenant (ADR 0073).
const (
	selectManaged = "id,deviceName,userPrincipalName,emailAddress,userDisplayName,operatingSystem,osVersion,manufacturer,model,serialNumber,azureADDeviceId,complianceState,managedDeviceOwnerType,enrolledDateTime,lastSyncDateTime,isEncrypted,physicalMemoryInBytes"
	selectEntra   = "id,deviceId,displayName,operatingSystem,operatingSystemVersion,manufacturer,model,isCompliant,isManaged,deviceOwnership,profileType,approximateLastSignInDateTime,registrationDateTime"
)

// Collect implements sdk.Collector: one run, one batch.
func (c *collector) Collect(ctx context.Context, emit sdk.Emitter) error {
	started := time.Now()
	rctx, cancel := collect.Context(ctx, c.t)
	defer cancel()

	fail := func(err error) error {
		return emit.Emit(ctx, collect.Failed(c.t, Kind, "", started, err))
	}
	secret, err := c.t.Password.Resolve()
	if err != nil {
		return fail(fmt.Errorf("client secret: %w", err))
	}
	if secret == "" {
		return fail(errors.New("client secret: the secret is empty"))
	}
	hc, err := c.t.HTTPClient()
	if err != nil {
		return fail(err)
	}
	cl := newClient(hc, c.graph, c.login, c.opts.TenantID, c.opts.ClientID, secret)
	if err := cl.authenticate(rctx); err != nil {
		return fail(err)
	}
	snap := &snapshot{}
	q := url.Values{"$select": {selectManaged}, "$top": {strconv.Itoa(c.pageSz)}}
	if snap.managed, err = listAll[managedDevice](rctx, cl, epManaged, q, permManagedDevices); err != nil {
		return fail(err)
	}
	var partial string
	if c.opts.EntraDevices {
		q := url.Values{"$select": {selectEntra}, "$top": {strconv.Itoa(c.pageSz)}}
		if snap.entra, err = listAll[entraDevice](rctx, cl, epEntra, q, permDevices); err != nil {
			// The Intune list is complete: keep it, but withdraw nothing, so a
			// device only Entra knows is not retired by a failed call.
			partial = err.Error()
			snap.entra = nil
		} else {
			snap.haveEntra = true
		}
	}

	b := sdk.NewBatch(c.t.Source(), sdk.ScopeFull)
	b.ObservedAt = time.Now().UTC()
	warnings := build(b, snap)
	if partial != "" {
		b.Scope = sdk.ScopePartial
	}
	collect.Succeeded(b, c.t, Kind, "", started, warnings)
	if partial != "" {
		b.Health.OK = false
		b.Health.Error = "partial collection: " + partial
	}
	return emit.Emit(ctx, b)
}
