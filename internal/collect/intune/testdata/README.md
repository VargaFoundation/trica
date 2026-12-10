# Fixtures of the intune collector

Every file here is **synthesised**, by hand, from the field names and value sets of the public
Microsoft Graph v1.0 documentation (`managedDevice` and `device` resources, December 2026). Nothing in
it was recorded from a tenant: the collector has never run against one (docs/plan/STATUS.md).

Everything is anonymised by construction: the tenant is `contoso.example`, GUIDs are
`00000000-0000-4000-8000-...`, `11111111-0000-...` (Intune ids), `22222222-0000-...` (Entra object ids)
and `aaaaaaaa-0000-...` (Entra device ids), serial numbers are `CTSO...`, people are invented.

`FakeIntune` serves a file at the request path without `.json` (`/v1.0/devices` is `v1.0/devices.json`);
`<name>.<token>.json` is the page asked with `$skiptoken=<token>`. `{{BASE}}` in a file is replaced by
the fake's URL (`@odata.nextLink` must point at the server that answers). The token endpoint
(`POST /<tenant>/oauth2/v2.0/token`) is code, not a file: it checks the form and answers the shapes the
identity platform uses, including a refusal whose `error_description` carries a trace id the collector
must not repeat.

| File | Mirrors | Content |
|---|---|---|
| `synthesised/v1.0/deviceManagement/managedDevices.json`, `.p2.json`, `.p3.json` | `GET /v1.0/deviceManagement/managedDevices?$select=...` | Three pages of two. 001: a Windows laptop, mixed-case e-mail. 002: a Mac, e-mail empty so the UPN is used, in grace period. 003: a Windows desktop (OptiPlex) with the placeholder serial `To Be Filled By O.E.M.` and a non-compliant, unencrypted state. 004: a personal iPhone with the all-zero Entra id Intune writes for an unregistered device. 005: an Android tablet (SM-X710), `configManager`. 006: a laptop with the placeholder serial `Default string`, no user, no timestamps (`0001-01-01T00:00:00Z`) and `isEncrypted: null`. |
| `synthesised/v1.0/devices.json`, `.p2.json` | `GET /v1.0/devices?$select=...` | Two pages. The Entra side of 001 and 002 (same `deviceId` as the Intune `azureADDeviceId`; `MacMDM` is how Entra names macOS), a personal unmanaged Windows device that only Entra knows (`isCompliant: null`), and a `Printer` profile that must be left out. |
