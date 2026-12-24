// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package connect

import (
	"net/url"
	"strings"
)

// Service is one somebody can connect in one press, because it publishes
// how an app introduces itself and signs a person in (discover.go): nobody
// makes an app there by hand, copies a client id or types a scope.
type Service struct {
	// Name is what it is called here, in tool names and on the command line.
	Name string `json:"name"`
	// Title is its own name, and What it holds, in a few words.
	Title string `json:"title"`
	What  string `json:"what"`
	// Address is its MCP server's.
	Address string `json:"address"`
	// Group is what people look for it under.
	Group string `json:"group"`
}

// services are the ones with a button. Each published, when this list was
// made, a description this package's rules accept (its own resource, an
// issuer that is who it says, PKCE with S256) and a way for an app to
// introduce itself. That is what each says of itself and not a promise: one
// may still take only the apps it knows, and then says so when it is asked,
// which the person is told as it said it. Any other server is connected the
// same way by its address.
var services = []Service{
	{"notion", "Notion", "pages and databases", "https://mcp.notion.com/mcp", "Documents"},
	{"canva", "Canva", "designs and images", "https://mcp.canva.com/mcp", "Documents"},
	{"figma", "Figma", "design files", "https://mcp.figma.com/mcp", "Documents"},
	{"miro", "Miro", "boards", "https://mcp.miro.com", "Documents"},
	{"dropbox", "Dropbox", "files and folders", "https://mcp.dropbox.com/mcp", "Documents"},
	{"calendly", "Calendly", "meeting times and bookings", "https://mcp.calendly.com", "Calendar"},
	{"cal-com", "Cal.com", "meeting times and bookings", "https://mcp.cal.com/mcp", "Calendar"},
	{"linear", "Linear", "issues and projects", "https://mcp.linear.app/mcp", "Work"},
	{"atlassian", "Atlassian", "Jira issues and Confluence pages", "https://mcp.atlassian.com/v1/mcp", "Work"},
	{"clickup", "ClickUp", "tasks and lists", "https://mcp.clickup.com/mcp", "Work"},
	{"monday", "monday.com", "boards and items", "https://mcp.monday.com/mcp", "Work"},
	{"airtable", "Airtable", "tables and records", "https://mcp.airtable.com/mcp", "Work"},
	{"intercom", "Intercom", "conversations and contacts", "https://mcp.intercom.com/mcp", "Customers"},
	{"close", "Close", "leads and calls", "https://mcp.close.com/mcp", "Customers"},
	{"resend", "Resend", "email sending", "https://mcp.resend.com/mcp", "Customers"},
	{"stripe", "Stripe", "payments and customers", "https://mcp.stripe.com", "Money"},
	{"paypal", "PayPal", "payments and invoices", "https://mcp.paypal.com/mcp", "Money"},
	{"square", "Square", "payments, orders and stock", "https://mcp.squareup.com/mcp", "Money"},
	{"xero", "Xero", "invoices and accounts", "https://mcp.xero.com/mcp", "Money"},
	{"sentry", "Sentry", "errors and releases", "https://mcp.sentry.dev/mcp", "Development"},
	{"supabase", "Supabase", "databases", "https://mcp.supabase.com/mcp", "Development"},
	{"vercel", "Vercel", "projects and deployments", "https://mcp.vercel.com", "Development"},
	{"cloudflare", "Cloudflare", "sites, domains and workers", "https://mcp.cloudflare.com/mcp", "Development"},
	{"webflow", "Webflow", "sites and their content", "https://mcp.webflow.com/mcp", "Development"},
	{"wix", "Wix", "sites, stores and bookings", "https://mcp.wix.com/mcp", "Development"},
	{"zapier", "Zapier", "actions in the other apps you use", "https://mcp.zapier.com/api/mcp/mcp", "Everything else"},
}

// Services are the ones with a button, in the order they are shown.
func Services() []Service { return append([]Service(nil), services...) }

// ServiceNamed is one of them, by its name.
func ServiceNamed(name string) (Service, bool) {
	for _, s := range services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// ServiceAt is what a pasted address is a service of: the one with a button
// at that host, or one of its own, called after its host.
func ServiceAt(address string) (Service, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil {
		return Service{}, errAddress(address)
	}
	u.Fragment, u.RawQuery = "", ""
	if err := checkEndpoint(u.String()); err != nil || !reHost.MatchString(strings.ToLower(u.Hostname())) {
		return Service{}, errAddress(address)
	}
	address = strings.TrimRight(u.String(), "/")
	for _, s := range services {
		if s.Address == address {
			return s, nil
		}
	}
	host := strings.ToLower(u.Hostname())
	title := host
	for _, front := range []string{"mcp.", "www.", "api."} {
		if t := strings.TrimPrefix(host, front); strings.Contains(t, ".") {
			title = t
		}
		if title != host {
			break
		}
	}
	return Service{Name: nameFor(host), Title: title, Address: address, Group: "Everything else"}, nil
}

type errAddress string

func (e errAddress) Error() string {
	return "“" + clip(string(e), 120) + "” is not the https address of a service, such as https://mcp.example.com/mcp"
}

// nameFor is a short name for a host: the part people know it by, without
// what every such host begins and ends with.
func nameFor(host string) string {
	labels := strings.Split(host, ".")
	for len(labels) > 2 && (labels[0] == "mcp" || labels[0] == "www" || labels[0] == "api") {
		labels = labels[1:]
	}
	if len(labels) > 1 {
		labels = labels[:len(labels)-1]
	}
	name := strings.Trim(strings.Join(labels, "-"), "-")
	if len(name) > 26 {
		name = strings.Trim(name[:26], "-")
	}
	if !reName.MatchString(name) {
		return "service"
	}
	return name
}
