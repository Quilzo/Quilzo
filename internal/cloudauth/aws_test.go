// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The signer gives the signatures AWS publishes for its own examples.
func TestSignV4MatchesAWSsPublishedExamples(t *testing.T) {
	creds := AWSCredentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	at := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)

	// The IAM ListUsers example of the signing process's documentation.
	req, _ := http.NewRequest(http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	SignV4(req, nil, creds, "us-east-1", "iam", at)
	if got, want := req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, "+
		"SignedHeaders=content-type;host;x-amz-date, Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7"; got != want {
		t.Errorf("ListUsers:\n got %s\nwant %s", got, want)
	}

	// The test suite's get-vanilla.
	req, _ = http.NewRequest(http.MethodGet, "https://example.amazonaws.com/", nil)
	SignV4(req, nil, creds, "us-east-1", "service", at)
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got,
		"SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31") {
		t.Errorf("get-vanilla: %s", got)
	}
}
