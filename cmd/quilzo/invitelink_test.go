// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/url"
	"testing"
)

// An invitation opens the site's sign-up with its code filled in, and goes
// on to the app the person is invited to. The code is after the #, so no
// server is sent it and none writes it down.
func TestAnInvitationOpensTheApp(t *testing.T) {
	root := appStore(t)
	const code = "AB12-CD34-EF56-GH78-JK90-MN12"
	if got := inviteLink(root, code); got != "" {
		t.Errorf("an address nobody can sign in at made the link %q", got)
	}
	setConfigs(t, root, map[string]string{"site.base_url": "https://vale.example"})
	if got := inviteLink(root, code); got != "https://vale.example/account#invite="+code {
		t.Errorf("before the app is published: %q", got)
	}
	publishNow(t, root)
	got := inviteLink(root, code)
	u, err := url.Parse(got)
	if err != nil || u.Host != "vale.example" || u.Path != "/account" || u.Query().Get("next") != "/board" || u.Fragment != "invite="+code {
		t.Fatalf("the link is %q", got)
	}
	if u.Fragment = ""; len(u.String()) >= len(got) || u.Query().Has("invite") {
		t.Errorf("the code is in what a server is sent: %q", got)
	}
}
