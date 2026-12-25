package saml

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ericfitz/tmi/internal/slogging"
)

// TestNoIdentityValuesLogged covers #1140: neither a rejected response nor an
// accepted assertion may put identity values or XML in the log.
func TestNoIdentityValuesLogged(t *testing.T) {
	dir := t.TempDir()
	if err := slogging.Initialize(slogging.Config{Level: slogging.LogLevelDebug, LogDir: dir, MaxSizeMB: 1, MaxBackups: 1, MaxAgeDays: 1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slogging.Initialize(slogging.Config{Level: slogging.LogLevelDebug, IsDev: true}) })

	f := newSpoofFixture(t)
	response := f.signedResponse(t, assertionOpts{
		subjectNameIDs: goodNameID,
		attributeStatement: `<saml:AttributeStatement><saml:Attribute Name="mail"><saml:AttributeValue>alice@example.com</saml:AttributeValue></saml:Attribute>` +
			`<saml:Attribute Name="displayName"><saml:AttributeValue>Alice Liddell</saml:AttributeValue></saml:Attribute></saml:AttributeStatement>`,
	})
	assertion, err := f.provider.ParseResponse(response)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.provider.ExtractUserInfoFromAssertion(assertion); err != nil {
		t.Fatal(err)
	}

	// Change a signed value, so the library rejects the response.
	xml, err := base64.StdEncoding.DecodeString(response)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(xml), "Alice Liddell", "Mallory Liddell", 1)
	if _, err := f.provider.ParseResponse(base64.StdEncoding.EncodeToString([]byte(tampered))); err == nil {
		t.Fatal("tampered response accepted")
	}

	logged, err := os.ReadFile(filepath.Join(dir, "tmi.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SAML response validation failed", "category=", "SAML attribute: mail"} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("log lacks %q", want)
		}
	}
	for _, leak := range []string{"alice@example.com", "Liddell", "<saml", "Response xmlns"} {
		if strings.Contains(string(logged), leak) {
			t.Errorf("log contains %q", leak)
		}
	}
	if strings.Contains(string(logged), "saml: unclassified") {
		t.Error("a bad signature must have its own category")
	}
}
