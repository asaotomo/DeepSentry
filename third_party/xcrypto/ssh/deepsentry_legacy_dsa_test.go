package ssh

import (
	"crypto/fips140"
	"testing"
)

func TestDeepSentryDSAFIPSExclusion(t *testing.T) {
	if !fips140.Enabled() {
		t.Skip("run with GODEBUG=fips140=on")
	}
	if _, err := hashFunc(InsecureKeyAlgoDSA); err == nil {
		t.Fatal("legacy DSA signatures must remain disabled in FIPS mode")
	}
}
