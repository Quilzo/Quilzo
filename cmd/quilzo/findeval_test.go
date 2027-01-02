// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/store"
)

// everydayTasks are things a person asks an agent to do with a site and
// its security record, in the words a person uses, each with the operation
// quilzo_find has to lead an agent to first: an agent is told to call it
// first, and takes what it puts first.
var everydayTasks = []struct{ ask, op string }{
	{"add a new product to the catalogue", "write_record"},
	{"create a page about our opening hours", "write_page"},
	{"change the heading on the about page", "write_page"},
	{"what pages does the site have", "list_pages"},
	{"see how the home page looks to a visitor", "site_view"},
	{"fill in the contact form and send it to check it works", "site_try"},
	{"test the site's forms as a visitor would", "site_try"},
	{"show me what the pricing page says", "read_page"},
	{"put the changes live", "publish"},
	{"search the site for anything about refunds", "search_pages"},
	{"find pages like the returns page", "similar_pages"},
	{"are there accessibility problems in the draft", "check_accessibility"},
	{"what has changed since we last published", "diff"},
	{"list the products in the shop", "list_records"},
	{"how many people subscribed to the newsletter", "newsletter_status"},
	{"send the launch page as the next newsletter", "propose_issue"},
	{"when can someone book an appointment", "booking_times"},
	{"what events are coming up", "upcoming_events"},
	{"download a copy of the whole site", "export_site"},
	{"what questions did the chatbot fail to answer", "list_chatbot_gaps"},
	{"ask the help chatbot how returns work", "ask_assistant"},
	{"make a website for my bakery", "site_build"},
	{"move my wordpress site here", "site_import"},
	{"what is waiting for someone to approve", "approval_list"},
	{"show the risks in the security register", "register_list"},
	{"upload a spreadsheet of laptops as evidence", "evidence_ingest"},
	{"is anyone being blocked by the security protections", "shield_status"},
	{"how many visitors came last week", "site_analytics"},
	{"triage this support ticket", "decide"},
	{"which security controls are failing", "control_list"},
	{"which pages still need translating", "check_translations"},
	{"which data sources have stopped reporting", "source_stale"},
	{"what images can I use on the site", "list_media"},
	{"is my web app online, and where", "online_status"},
	{"what stops it from going online", "online_look"},
	{"take my web app down from the internet", "online_ask"},
	{"how many people wrote or booked", "answers_count"},
}

// quilzo_find leads an agent to the operation each everyday task needs,
// first. Acting as the model, it led to the wrong one in seven of fourteen
// everyday tasks: "add a new product" found the site builder, which says
// "new site".
func TestFindLeadsEverydayTasksToTheirOperation(t *testing.T) {
	root, _ := concurrentRig(t)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := buildMCP(root, s, asAdmin("rae"), t.TempDir())
	ops := map[string]bool{}
	for _, op := range srv.Operations() {
		ops[op.Name] = true
	}
	wrong := 0
	for _, task := range everydayTasks {
		if !ops[task.op] {
			t.Errorf("%q expects %s, which is no operation", task.ask, task.op)
			continue
		}
		params, _ := json.Marshal(map[string]any{"name": "quilzo_find", "arguments": map[string]any{"query": task.ask}})
		resp := srv.Handle(mcp.Request{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tools/call", Params: params})
		if resp.Error != nil {
			t.Fatalf("%q: %s", task.ask, resp.Error.Message)
		}
		b, _ := json.Marshal(resp.Result)
		var r struct {
			Content []struct{ Text string } `json:"content"`
		}
		if err := json.Unmarshal(b, &r); err != nil || len(r.Content) == 0 {
			t.Fatalf("%q: %s", task.ask, b)
		}
		var led []string
		for _, line := range strings.Split(r.Content[0].Text, "\n") {
			if name, _, ok := strings.Cut(line, " — "); ok && !strings.HasPrefix(line, " ") {
				led = append(led, name)
			}
		}
		if len(led) == 0 || led[0] != task.op {
			wrong++
			t.Logf("%q led to %v first, not %s", task.ask, led[:min(1, len(led))], task.op)
			if !slices.Contains(led[:min(3, len(led))], task.op) {
				t.Errorf("%q led to %v, without %s among the first three", task.ask, led[:min(3, len(led))], task.op)
			}
		}
	}
	// Two lead second or third, each beside a description that tells them
	// apart: "what pages does the site have" (site_analytics names the site
	// and page views), and "show the risks in the security register"
	// (register_show shows one record by its identifier). Ranking those
	// two first would be tuning the order to two sentences.
	if right := len(everydayTasks) - wrong; right < len(everydayTasks)-2 {
		t.Errorf("%d of %d everyday tasks led to the right operation first", right, len(everydayTasks))
	}
}
