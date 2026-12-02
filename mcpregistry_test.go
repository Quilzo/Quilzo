// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// The listing in the official MCP Registry (server.json), checked against
// what it describes.
//
// The registry takes a listing it cannot run: it checks the name against
// the publisher and the image's label against the name, and nothing else.
// A listing that starts the image with a mount it does not use, or a
// command it does not have, is published all the same and fails in every
// client that installs it. So the pieces that must agree are held together
// here, where a change to one shows in the others before a release.

type serverListing struct {
	Name       string `json:"name"`
	Repository struct {
		URL string `json:"url"`
	} `json:"repository"`
	Description string `json:"description"`
	Version     string `json:"version"`
	Packages    []struct {
		RegistryType string `json:"registryType"`
		Identifier   string `json:"identifier"`
		Transport    struct {
			Type string `json:"type"`
		} `json:"transport"`
		RuntimeArguments []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"runtimeArguments"`
		PackageArguments []struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"packageArguments"`
		EnvironmentVariables []struct {
			Name     string `json:"name"`
			IsSecret bool   `json:"isSecret"`
		} `json:"environmentVariables"`
	} `json:"packages"`
	Remotes []struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"remotes"`
}

func TestTheMCPRegistryListingDescribesThisImage(t *testing.T) {
	var l serverListing
	if err := json.Unmarshal([]byte(read(t, "server.json")), &l); err != nil {
		t.Fatalf("server.json: %v", err)
	}
	// The registry's own limit, which it applies at publishing.
	if n := len([]rune(l.Description)); n == 0 || n > 100 {
		t.Errorf("the description is %d characters; the registry takes 1 to 100", n)
	}
	// The name is the label the registry reads from the image.
	label := regexp.MustCompile(`(?m)^LABEL\s+io\.modelcontextprotocol\.server\.name="([^"]+)"\s*$`).
		FindStringSubmatch(read(t, "Dockerfile"))
	if label == nil {
		t.Fatal("the Dockerfile carries no io.modelcontextprotocol.server.name label, which the registry reads as proof the image is the listing's")
	}
	if label[1] != l.Name {
		t.Errorf("server.json names %q and the image is labelled %q; the registry refuses a listing unless both are the same", l.Name, label[1])
	}
	// The release publishes as its own GitHub identity, which the registry
	// grants io.github.OWNER/* with OWNER spelt as GitHub spells the login,
	// and it compares case by case: io.github.quilzo/ is refused to a
	// workflow in Quilzo/Quilzo. The repository's address carries the
	// login's spelling, so the two are held to each other.
	owner, _, _ := strings.Cut(strings.TrimPrefix(l.Repository.URL, "https://github.com/"), "/")
	if owner == "" || !strings.HasPrefix(l.Repository.URL, "https://github.com/") {
		t.Errorf("server.json's repository is %q; it is the GitHub repository that publishes the listing", l.Repository.URL)
	} else if !strings.HasPrefix(l.Name, "io.github."+owner+"/") {
		t.Errorf("server.json names %q; the release can publish only io.github.%s/..., spelt as the repository's owner is", l.Name, owner)
	}
	if len(l.Packages) != 1 {
		t.Fatalf("server.json lists %d packages; it describes the one image", len(l.Packages))
	}
	p := l.Packages[0]
	if p.RegistryType != "oci" || p.Identifier != "ghcr.io/quilzo/quilzo:"+l.Version {
		t.Errorf("the package is %s %s; it is the image the release pushes, ghcr.io/quilzo/quilzo:%s", p.RegistryType, p.Identifier, l.Version)
	}
	if p.Transport.Type != "stdio" {
		t.Errorf("the image is started over %s; `quilzo mcp` speaks stdio", p.Transport.Type)
	}
	// Started as the documented installation is: the volume at /srv, which
	// holds the store the entrypoint names, and the command `mcp`.
	entry := entrypoint(t)
	if !strings.Contains(strings.Join(entry, " "), "--root /srv/store") {
		t.Fatalf("the entrypoint is %v; this test expects it to name the store at /srv/store", entry)
	}
	mounted := false
	for _, a := range p.RuntimeArguments {
		if (a.Name == "--volume" || a.Name == "-v") && strings.HasSuffix(a.Value, ":/srv") {
			mounted = true
		}
	}
	if !mounted {
		t.Error("the listing mounts nothing at /srv, so a client would start Quilzo on an empty store of its own")
	}
	if len(p.PackageArguments) != 1 || p.PackageArguments[0].Type != "positional" || p.PackageArguments[0].Value != "mcp" {
		t.Errorf("the listing passes %+v; the agent interface is the command mcp", p.PackageArguments)
	}
	token := false
	for _, e := range p.EnvironmentVariables {
		if e.Name == "QUILZO_TOKEN" && e.IsSecret {
			token = true
		}
	}
	if !token {
		t.Error("the listing asks for no QUILZO_TOKEN marked secret; a store with an administrator answers nobody without one")
	}
	// The remote is the admin's /mcp, at the address each installation has.
	if len(l.Remotes) != 1 || l.Remotes[0].Type != "streamable-http" || !strings.HasSuffix(l.Remotes[0].URL, "/mcp") ||
		!strings.Contains(l.Remotes[0].URL, "{") {
		t.Errorf("the remotes are %+v; there is one, the streamable HTTP interface at /mcp on each installation's own host", l.Remotes)
	}
}

// The release publishes the listing after the image it names, as its own
// GitHub identity, with the publisher checked against its signature.
func TestEachReleaseIsPublishedToTheMCPRegistry(t *testing.T) {
	const name = "release.yml"
	jobs := workflowJobs(t, name, workflow(t, name))
	job, ok := jobs["mcp-registry"]
	if !ok {
		t.Fatalf("%s has no mcp-registry job", name)
	}
	if needs, _ := job["needs"].(string); needs != "image" {
		t.Errorf("mcp-registry needs %v; it must wait for the image, whose label the registry reads", job["needs"])
	}
	perms, _ := job["permissions"].(map[string]any)
	if perms["id-token"] != "write" {
		t.Error("mcp-registry cannot sign in as the workflow without id-token: write")
	}
	if id, _ := stepRunning(t, name, jobs, "cosign verify-blob", "mcp-publisher"); id != "mcp-registry" {
		t.Errorf("the publisher is checked against its signature in %s, not in mcp-registry", id)
	}
	if id, _ := stepRunning(t, name, jobs, "mcp-publisher login github-oidc", "mcp-publisher publish"); id != "mcp-registry" {
		t.Errorf("the listing is published from %s", id)
	}
	if id, _ := stepRunning(t, name, jobs, "tools/list", "--volume mcp:/srv", "io.modelcontextprotocol.server.name"); id != "image" {
		t.Errorf("the image is asked to answer MCP in %s, not in the job that pushes it", id)
	}
}
