// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package saml

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

// What an identity provider's answer is altered into by whoever carries it
// says what the provider signed, or is refused.
func FuzzResponse(f *testing.F) {
	type kept struct {
		p    *Provider
		want string
	}
	said := func(a *Assertion) string {
		b, err := json.Marshal([]any{a.ID, a.Issuer, a.NameID, a.NameIDFormat, a.SessionIndex, a.AuthnInstant, a.AuthnContext,
			a.SessionNotOnOrAfter, a.Until, a.Attributes, a.FriendlyAttributes})
		if err != nil {
			f.Fatal(err)
		}
		return string(b)
	}
	var all []kept
	for _, fx := range fixtures(f) {
		x, p := fixtureXML(f, fx.Name), fixtureProvider(f, fx.IdP)
		f.Add(uint(len(all)), []byte(x))
		k := kept{p: p}
		if a, err := p.ParseResponse(b64(x), fixtureRequest, fixtureNow); err == nil {
			k.want = said(a)
		}
		all = append(all, k)
	}
	f.Fuzz(func(t *testing.T, i uint, x []byte) {
		at := all[i%uint(len(all))]
		a, err := at.p.ParseResponse(base64.StdEncoding.EncodeToString(x), fixtureRequest, fixtureNow)
		if err != nil {
			return
		}
		// Two of a provider's answers may both hold, so it is one of them.
		got := said(a)
		for _, k := range all {
			if k.want == got {
				return
			}
		}
		t.Errorf("the provider never said %s", got)
	})
}

// An identity provider's metadata is somebody's file: read or refused, and
// what is read is an address over https and keys that can be used.
func FuzzMetadata(f *testing.F) {
	f.Add([]byte(`<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="https://a.example"><IDPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"><KeyDescriptor use="signing"><KeyInfo xmlns="http://www.w3.org/2000/09/xmldsig#"><X509Data><X509Certificate>AAAA</X509Certificate></X509Data></KeyInfo></KeyDescriptor><SingleSignOnService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect" Location="https://a.example/sso"/></IDPSSODescriptor></EntityDescriptor>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := ParseMetadata(b)
		if (m == nil) == (err == nil) {
			t.Fatalf("%+v and %v", m, err)
		}
		if m == nil {
			return
		}
		for _, c := range m.Certs {
			_ = Fingerprint(c)
		}
	})
}
