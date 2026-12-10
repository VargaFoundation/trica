package intune

import (
	"bytes"
	"encoding/json"
	"strings"
)

// The decode structs below are an allow-list: a field that is not declared is
// never read, so it cannot reach a batch. A managed device's answer also
// carries what identifies a person's phone (IMEI, phone number, Wi-Fi MAC,
// UDID, ICCID) and what unlocks it (activation lock bypass code); none of it
// is declared here, and privacy_test.go keeps it so.

// str is a scalar read as text; null, objects and arrays read as "". Graph
// returns null for what it does not know, which must degrade to "unset".
type str string

func (s *str) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] == '{' || b[0] == '[' || string(b) == "null" {
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = str(strings.TrimSpace(v))
		return nil
	}
	*s = str(b)
	return nil
}

// managedDevice is one entry of GET /v1.0/deviceManagement/managedDevices.
type managedDevice struct {
	ID                str    `json:"id"`
	DeviceName        str    `json:"deviceName"`
	UserPrincipalName str    `json:"userPrincipalName"`
	EmailAddress      str    `json:"emailAddress"`
	UserDisplayName   str    `json:"userDisplayName"`
	OperatingSystem   str    `json:"operatingSystem"`
	OSVersion         str    `json:"osVersion"`
	Manufacturer      str    `json:"manufacturer"`
	Model             str    `json:"model"`
	SerialNumber      str    `json:"serialNumber"`
	AzureADDeviceID   str    `json:"azureADDeviceId"`
	ComplianceState   str    `json:"complianceState"`
	OwnerType         str    `json:"managedDeviceOwnerType"`
	EnrolledDateTime  str    `json:"enrolledDateTime"`
	LastSyncDateTime  str    `json:"lastSyncDateTime"`
	IsEncrypted       *bool  `json:"isEncrypted"`
	PhysicalMemory    *int64 `json:"physicalMemoryInBytes"`
}

// entraDevice is one entry of GET /v1.0/devices.
type entraDevice struct {
	ID                            str   `json:"id"`
	DeviceID                      str   `json:"deviceId"`
	DisplayName                   str   `json:"displayName"`
	OperatingSystem               str   `json:"operatingSystem"`
	OperatingSystemVersion        str   `json:"operatingSystemVersion"`
	Manufacturer                  str   `json:"manufacturer"`
	Model                         str   `json:"model"`
	IsCompliant                   *bool `json:"isCompliant"`
	IsManaged                     *bool `json:"isManaged"`
	DeviceOwnership               str   `json:"deviceOwnership"`
	ProfileType                   str   `json:"profileType"`
	ApproximateLastSignInDateTime str   `json:"approximateLastSignInDateTime"`
	RegistrationDateTime          str   `json:"registrationDateTime"`
}

// page is the envelope of every Graph collection.
type page struct {
	Value    json.RawMessage `json:"value"`
	NextLink str             `json:"@odata.nextLink"`
}
