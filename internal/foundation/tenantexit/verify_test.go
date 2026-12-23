package tenantexit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Compare writes the tenant and the companies of a manifest into SQL, and a manifest is a file that came from somewhere.
func TestAManifestNamesTenantAndCompaniesByTheirIDs(t *testing.T) {
	for _, manifest := range []string{
		`{"format": "idp-brant-tenant-export/1", "tenant": "t' OR true --", "companies": ["company.A"]}`,
		`{"format": "idp-brant-tenant-export/1", "tenant": "t", "companies": ["company.A", "x' OR true --"]}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, manifestFile), []byte(manifest), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "which is no tenant or company ID") {
			t.Errorf("%s: %v", manifest, err)
		}
	}
}
