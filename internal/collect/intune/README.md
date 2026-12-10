# intune collector

Reads the **laptops, desktops, phones and tablets** of a company from **Microsoft Intune** (managed devices)
and, optionally, **Microsoft Entra ID** (registered devices), through **Microsoft Graph v1.0**, read-only
([ADR 0073](../../../docs/adr/0073-end-user-devices-from-intune.md)). One target is one tenant.

> Status: **synthesised** fixtures only (`testdata/README.md`), built from the Graph v1.0 documentation. Never
> run against a real tenant: `docs/plan/STATUS.md` and the ADR list what to confirm on the first run.

## Target

```yaml
- kind: intune
  name: contoso                     # source "intune:contoso"
  # address: https://graph.microsoft.com   # default; https://graph.microsoft.us for a sovereign cloud
  password: file:/var/run/secrets/collect/contoso/client-secret   # the app registration's client secret
  interval: 1h                      # last_check_in changes at each device sync: do not poll every 5 minutes
  timeout: 2m
  options:
    tenant_id: 00000000-0000-0000-0000-000000000000   # the directory (tenant) id, or contoso.example
    client_id: 00000000-0000-0000-0000-000000000000   # the application (client) id
    entra_devices: false            # true: also /v1.0/devices (Device.Read.All)
    # login_address: https://login.microsoftonline.com  # default
    # page_size: 200                # 1 to 999
```

`address` and `login_address` are bare `https` origins. `username` is unused.

## The Entra app registration

1. Microsoft Entra admin center, **App registrations**, **New registration** (single tenant, no redirect URI).
2. **Certificates and secrets**, **New client secret**; copy the value into the secret store trica reads
   (a Kubernetes Secret mounted as a file, or an environment variable): the target's `password` is the reference.
3. **API permissions**, **Add a permission**, **Microsoft Graph**, **Application permissions** (not Delegated), read-only:
   - `DeviceManagementManagedDevices.Read.All` (always);
   - `Device.Read.All` (only with `entra_devices: true`).
4. **Grant admin consent** for the tenant. An Intune licence must be active (Graph answers managed devices only then).

Without consent the run fails and the health message names the missing permission.

## Network

Egress to `login.microsoftonline.com:443` (token) and `graph.microsoft.com:443`. `HTTPS_PROXY` is honoured. A
NetworkPolicy cannot name a DNS name: use an FQDN-aware policy (Cilium `toFQDNs`) or allow 443 to the Internet.
The Helm chart needs no change.

## What is read

| Call | Used for |
|---|---|
| `POST {login}/{tenant}/oauth2/v2.0/token` (client credentials) | the token, kept for the run |
| `GET /v1.0/deviceManagement/managedDevices?$select=...&$top=N` (+ `@odata.nextLink`) | one `device` per managed device and its person |
| `GET /v1.0/devices?$select=...&$top=N` (+ `@odata.nextLink`), `entra_devices` | the Entra view of those devices, and the devices Intune does not manage |

## Mapping

| Graph | trica |
|---|---|
| `id` | `device` identity `intune_device_id` |
| `azureADDeviceId` / Entra `deviceId` | identity `entra_device_id` (not when empty or all zeros): joins the Intune and Entra views |
| `serialNumber` | identity `serial`, only when plausible (no `None`, `Default string`, `To Be Filled By O.E.M.`, zeros, too short...) |
| `deviceName` / `displayName` | identity `name` (weak) |
| `manufacturer`, `model`, `operatingSystem`, `osVersion`, `physicalMemoryInBytes` | `vendor`, `model`, `os_name`, `os_version`, `memory_bytes` (when above 0) |
| OS + model | `role`: `phone`/`tablet` for iOS, iPadOS, Android; `desktop` when the model says so; `laptop` otherwise for Windows, macOS, Linux, ChromeOS; `other` for the rest |
| `complianceState` / `isCompliant` | `compliance` |
| `managedDeviceOwnerType` / `deviceOwnership` | `ownership` |
| `lastSyncDateTime`, `enrolledDateTime`, `isEncrypted` | `last_check_in`, `enrolled_at`, `encrypted` |
| Intune / Entra only | `management`: `intune` or `entra` |
| `emailAddress` (else `userPrincipalName`), `userDisplayName` | `person` (`email` lower-cased, `name`) and `used_by` |

Left out on purpose: IMEI, phone number, Wi-Fi and Ethernet MAC, UDID, ICCID, activation-lock code, notes
(personal data or secrets; not in `$select`, not decoded), and the Entra registered owner (one request per device).

## Failure

A failed token request or managed-devices call is a failed run: no objects, nothing withdrawn. A failed
`/v1.0/devices` call keeps the Intune view, makes the batch partial and the health not ok. A device that leaves Intune
becomes `absent` through the normal sweep, never deleted. Throttling (429, 503, 504) is retried within the target's
timeout, honouring `Retry-After`.
