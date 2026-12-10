# ADR-0073: The equipment of the company's people, from Microsoft Intune and Entra ID

- **Status**: accepted (2026-12)
- **Concerns**: `internal/collect/intune` (new module `intune`), `internal/schema/builtin.yaml` (additive),
  `internal/place` (`EndUserRoles`), `internal/topomap`, `internal/api` (`mounted=false`), `web/src/inventory`
  (`kind.ts`, `Fleet.tsx`, labels), `docs/reference/collectors.md`. Builds on ADR 0005 (single writer), 0006
  (identity), 0007 (absence), 0026 (runner), 0055 (modules describe themselves), 0058 and 0068 (devices outside
  racks), 0071 (people declared by the catalog). `pkg/sdk` is untouched.

## Context

trica inventories what stands in racks and rooms. The estate also has the equipment people carry or sit at:
laptops, desktops, phones, tablets. A company that runs Microsoft 365 already has the list in **Microsoft
Intune** (managed devices) and **Microsoft Entra ID** (registered devices), reachable through **Microsoft
Graph** with an application identity. Without it, "whose laptop is this, is it encrypted, when did it last
report" has no answer in the CMDB, and a person (declared by the catalog, ADR 0071) has no hardware.

## Decision

1. **A collector module `intune`** reads Microsoft Graph v1.0, read-only. Authentication is OAuth 2.0 client
   credentials: one `POST {login_address}/{tenant_id}/oauth2/v2.0/token` (scope
   `https://graph.microsoft.com/.default`; it creates a token, not data), then `GET` only. The token lives in
   the client for the run. The client secret is the target's `password`, a `file:` or `env:` reference as for
   every collector. Endpoints: `/v1.0/deviceManagement/managedDevices` (always; Application permission
   `DeviceManagementManagedDevices.Read.All`) and, with `options.entra_devices`, `/v1.0/devices` (`Device.Read.All`).
2. **Safety of the credentials.** Redirects are never followed; both base addresses must be bare `https` origins;
   an `@odata.nextLink` is followed only when it has the scheme and host (with port) of the configured address,
   is under `/v1.0/` and has no `..` (it carries the bearer token); a repeated link or more than 500 pages is an
   error. Errors and the health message contain the HTTP status, the OAuth error code and the AADSTS numbers of a
   refused token request, and the **name of the missing Application permission** for a 401/403, and never the
   secret, the token, a header, a URL echoed by the transport or a response body (`error_description` carries trace
   ids and is dropped). The decode structs are an allow-list: IMEI, phone number, Wi-Fi/Ethernet MAC, UDID, ICCID,
   activation-lock code and notes are neither asked in `$select` nor decoded (`TestPrivacyAllowList`).
3. **Throttling.** 429, 503 and 504 are retried up to 3 attempts per request; the wait is `Retry-After` (seconds or
   date) or 1 s, 2 s; a wait above 60 s or beyond the run's deadline fails the run at once with a message saying
   so. `page_size` (1 to 999, default 200) is `$top`.
4. **Mapping: one `device` per managed device**, `confidence: observed`.
   - Identities (strong): `intune_device_id` (`managedDevice.id`), `entra_device_id` (`azureADDeviceId`, lower-cased,
     unless empty or all-zero: Intune writes zeros for a device not registered in Entra), `serial` **only when
     plausible**. Name is weak. A placeholder serial would merge two different laptops through the strong `serial`
     identity, so it is dropped: shorter than 4 characters, only zeros and separators, one repeated character, or a
     known BIOS default (`None`, `Default string`, `To Be Filled By O.E.M.`, `System Serial Number`, `Not
     Specified`, `0123456789`, ...), table-driven in `TestPlausibleSerial`.
   - Attributes: `vendor`, `model`, `os_name`, `os_version`, `memory_bytes` (when above 0), `compliance`
     (`complianceState`: `inGracePeriod` to `in_grace_period`, `configManager` to `config_manager`, unknown values to
     `unknown`), `ownership` (`managedDeviceOwnerType`), `last_check_in` (`lastSyncDateTime`), `enrolled_at`
     (`enrolledDateTime`), `encrypted` (`isEncrypted`), `management` (`intune`; `entra` for a device only Entra
     knows). Graph's `0001-01-01T00:00:00Z` ("never") and `null` leave the attribute unset.
   - **Role** (`laptop`, `desktop`, `phone`, `tablet`, `other`). The v1.0 `managedDevice` has **no chassis type**
     (it exists in the beta API only; asking for an unknown property can fail the whole call), so the role comes
     from the operating system and the model, never from the name: iOS/iPadOS/Android are phones unless the model
     says tablet (`iPad`, `Tab`, `Pad`, Samsung `SM-T`/`SM-X`, ...); Windows, macOS, Linux and ChromeOS are
     desktops when the model says so (`OptiPlex`, `ThinkCentre`, `Mac mini`, `iMac`, `Mac Studio`, `SFF`, ...),
     `other` for a virtual machine, a Surface Hub or a HoloLens, and **laptop otherwise**: most managed Windows and
     macOS machines are laptops, and a wrong guess costs one word on a page where `other` would hide the device from
     the laptop filter. Anything else is `other`. An operator cannot override it in this version.
   - **Person**: identity `email` = the lower-cased `emailAddress` when it looks like one, else the lower-cased
     `userPrincipalName`; `name` = `userDisplayName`. A device with neither has no user. Relation
     **`used_by`** device to person. The catalog (ADR 0071) identifies a person by `email` too, so a person declared
     there and observed here is one object.
   - **One object per device across views.** With `entra_devices`, an Entra device whose `deviceId` is a managed
     device's `azureADDeviceId` adds nothing but the values Intune did not give; an Entra device Intune does not know
     is a device of its own (`management: entra`, role from OS and model, `compliance` from `isCompliant` and
     `isManaged`, `last_check_in` from `approximateLastSignInDateTime`). Printer, shared, IoT and secure-VM profiles
     are skipped. Two Intune records with one Entra id (a re-enrolled laptop): the most recently synchronised keeps
     the Entra identity, the other is reported in the warnings and keeps its Intune identity only.
   - The Entra registered owner is **not read**: `registeredOwners` is a per-device call (thousands of requests per
     run) and the permission it needs beyond `Device.Read.All` was not confirmed against the documentation. The user
     comes from Intune.
5. **Scope and failure.** A run is full when every call it makes answers: absence is then the engine's normal
   sweep (ADR 0007), a device gone from Intune becomes `absent`, nothing is deleted, its person stays. A failed
   managed-devices call or token request is a failed run (no objects, withdraws nothing). A failed Entra call
   with `entra_devices` keeps the Intune view but makes the batch partial and the health not ok.
6. **Schema, additive.** `device.role` gains `laptop`, `desktop`, `phone`, `tablet`; `device` gains
   `intune_device_id` and `entra_device_id` (identity strong), `compliance` (`compliant`, `noncompliant`,
   `in_grace_period`, `config_manager`, `conflict`, `error`, `unknown`), `ownership` (`company`, `personal`,
   `unknown`), `last_check_in`, `enrolled_at`, `encrypted`, `management`; a relation `used_by` from `device` to
   `person`, with no impact propagation. English and French labels; the web has a word and an icon for each role.
7. **End-user devices are not rack equipment.** `place.EndUserRoles` is the one list; the topology map no longer
   files an unplaced laptop, desktop, phone or tablet under "Unplaced" (nor counts it in `unplaced_devices`) unless
   a person placed it in a room (`located_in`); the rack page's `mounted=false` candidates leave them out; the fleet
   board of racked equipment asks for `-role:laptop,desktop,phone,tablet`. `TestEndUserRolesAgreeWithSchemaAndWeb`
   keeps Go, the schema and `kind.ts` equal. Nothing flags a laptop as a discrepancy for being in no rack: no check
   did.

## Consequences

- An estate of several thousand devices is read in a few dozen requests every interval; `last_check_in` changes
  with each synchronisation, so the history of that attribute grows with the interval (the default 5 minutes is
  too frequent for this source: set `interval: 1h` or more in the target).
- The object page and the TQL work from the schema: `role:laptop compliance:noncompliant`, `encrypted:false`,
  `rel.used_by:alice@contoso.example`.

## Not verified (never run against a real tenant)

The fixtures are synthesised from the Microsoft Graph v1.0 documentation (read in December 2026). To confirm on the
first real run: `physicalMemoryInBytes` in `$select` of the list call (documented as available on request; if Graph
refuses it, remove it from `selectManaged`, memory then stays unset); that `$top` 999 is accepted for `/devices` and
200 for `managedDevices`; that `profileType` is selectable on `/devices`; the exact values of `operatingSystem` for Entra devices (`MacMDM` for macOS is documented in practice, not in the resource page; any name starting with `mac` is read as macOS, `iOS`, `iPadOS`, `Android`, `Windows`, `Linux` and `Chrome` likewise); the values of `deviceOwnership`.
