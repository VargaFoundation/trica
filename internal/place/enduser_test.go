package place_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/graalsystems/trica/internal/place"
	"github.com/graalsystems/trica/internal/schema"
)

// The end-user roles are values of the schema's device role, and the web
// states the same list: one list, three places, kept equal here.
func TestEndUserRolesAgreeWithSchemaAndWeb(t *testing.T) {
	roles := schema.Builtin().Types["device"].Attributes["role"].Values
	for _, r := range place.EndUserRoles {
		if !slices.Contains(roles, r) {
			t.Errorf("%s is not a device role of the schema", r)
		}
		if !place.IsEndUserRole(r) {
			t.Errorf("IsEndUserRole(%s) is false", r)
		}
	}
	for _, r := range []string{"server", "switch", "nas", "access_point", "camera", "other", ""} {
		if place.IsEndUserRole(r) {
			t.Errorf("%q is not an end-user role", r)
		}
	}
	src, err := os.ReadFile("../../web/src/inventory/kind.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`END_USER_ROLES = \[([^\]]*)\]`).FindSubmatch(src)
	if m == nil {
		t.Fatal("END_USER_ROLES not found in web/src/inventory/kind.ts")
	}
	var web []string
	for _, f := range strings.Split(string(m[1]), ",") {
		if f = strings.Trim(strings.TrimSpace(f), `"`); f != "" {
			web = append(web, f)
		}
	}
	if !slices.Equal(web, place.EndUserRoles) {
		t.Errorf("web lists %v, Go lists %v", web, place.EndUserRoles)
	}
}
