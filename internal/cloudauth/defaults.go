// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// What a machine set up for a cloud's tools already says about where its
// calls go, so a route made on it needs to be told less. Each is read
// where the cloud's own tools read it, and nothing here asks the network.

// AWSRegion is the region this machine's AWS tools use, and where that
// was read: AWS_REGION, AWS_DEFAULT_REGION, then the profile's region in
// the shared config file. Empty when none is set.
func AWSRegion() (region, from string) {
	for _, k := range []string{"AWS_REGION", "AWS_DEFAULT_REGION"} {
		if v := os.Getenv(k); v != "" {
			return v, k
		}
	}
	name := os.Getenv("AWS_PROFILE")
	section := "default"
	if name != "" && name != "default" {
		section = "profile " + name
	}
	home, _ := os.UserHomeDir()
	conf := firstNonEmpty(os.Getenv("AWS_CONFIG_FILE"), filepath.Join(home, ".aws", "config"))
	if kv, ok := iniSection(conf, section); ok && kv["region"] != "" {
		return kv["region"], "the " + section + " profile in " + conf
	}
	return "", ""
}

// GoogleProject is the Google Cloud project this machine's tools use, and
// where that was read: GOOGLE_CLOUD_PROJECT, CLOUDSDK_CORE_PROJECT, then
// the project the credentials name (key, when given, or the file
// GOOGLE_APPLICATION_CREDENTIALS names, or gcloud's login). Empty when
// none says.
func GoogleProject(key []byte) (project, from string) {
	for _, k := range []string{"GOOGLE_CLOUD_PROJECT", "CLOUDSDK_CORE_PROJECT"} {
		if v := os.Getenv(k); v != "" {
			return v, k
		}
	}
	read := func(b []byte, where string) (string, string) {
		var f googleFile
		if json.Unmarshal(b, &f) != nil {
			return "", ""
		}
		if f.ProjectID != "" {
			return f.ProjectID, where
		}
		if f.QuotaProject != "" {
			return f.QuotaProject, where
		}
		return "", ""
	}
	if len(key) > 0 {
		return read(key, "the route's sealed key")
	}
	for _, f := range []string{os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"), gcloudFile()} {
		if f == "" {
			continue
		}
		if b, err := atomicfile.Read(f); err == nil {
			if p, w := read(b, f); p != "" {
				return p, w
			}
		}
	}
	return "", ""
}
