// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// clean is an environment with no cloud identity in it, and every service
// this package calls pointed at nothing that answers.
func clean(t *testing.T) {
	t.Helper()
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE",
		"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN",
		"AWS_ROLE_SESSION_NAME", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE",
		"GOOGLE_APPLICATION_CREDENTIALS", "CLOUDSDK_CONFIG", "APPDATA", "AZURE_TENANT_ID", "AZURE_CLIENT_ID",
		"AZURE_CLIENT_SECRET", "AZURE_FEDERATED_TOKEN_FILE", "AZURE_AUTHORITY_HOST", "IDENTITY_ENDPOINT",
		"IDENTITY_HEADER"} {
		t.Setenv(k, "")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // what Windows calls it
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	nowhere := "http://127.0.0.1:1"
	for _, v := range []*string{&imdsBase, &containerHost, &googleMetadata, &azureIMDS, &googleTokenURL, &entraBase} {
		old := *v
		*v = nowhere
		t.Cleanup(func() { *v = old })
	}
	oldSTS := stsHost
	stsHost = func(string) string { return nowhere }
	t.Cleanup(func() { stsHost = oldSTS })
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// -- AWS ---------------------------------------------------------------------

func TestTheAWSChainReadsWhatTheSDKsRead(t *testing.T) {
	ctx := context.Background()
	t.Run("nothing", func(t *testing.T) {
		clean(t)
		if _, err := (&AWS{Region: "us-east-1"}).Credentials(ctx); !errors.Is(err, ErrNoAWSIdentity) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("environment", func(t *testing.T) {
		clean(t)
		t.Setenv("AWS_ACCESS_KEY_ID", "AKIAENV")
		t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
		t.Setenv("AWS_SESSION_TOKEN", "session")
		c, err := (&AWS{Region: "us-east-1"}).Credentials(ctx)
		if err != nil || c.AccessKeyID != "AKIAENV" || c.SessionToken != "session" || c.Source != "the environment" {
			t.Fatalf("%+v %v", c, err)
		}
	})
	t.Run("profile", func(t *testing.T) {
		clean(t)
		dir := t.TempDir()
		creds := filepath.Join(dir, "credentials")
		os.WriteFile(creds, []byte("[default]\naws_access_key_id = AKIADEF\naws_secret_access_key = d\n\n"+
			"[work]\naws_access_key_id=AKIAWORK\naws_secret_access_key=w\n"), 0o600)
		conf := filepath.Join(dir, "config")
		os.WriteFile(conf, []byte("[profile sso]\nsso_session = corp\nregion = eu-west-1\n"), 0o600)
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", creds)
		t.Setenv("AWS_CONFIG_FILE", conf)
		if c, err := (&AWS{}).Credentials(ctx); err != nil || c.AccessKeyID != "AKIADEF" {
			t.Fatalf("default: %+v %v", c, err)
		}
		t.Setenv("AWS_PROFILE", "work")
		if c, err := (&AWS{}).Credentials(ctx); err != nil || c.AccessKeyID != "AKIAWORK" ||
			!strings.Contains(c.Source, "profile work") {
			t.Fatalf("work: %+v %v", c, err)
		}
		t.Setenv("AWS_PROFILE", "sso")
		if _, err := (&AWS{}).Credentials(ctx); err == nil || !strings.Contains(err.Error(), "sso_session") ||
			!strings.Contains(err.Error(), "export-credentials") {
			t.Fatalf("an SSO profile was not named with what to do: %v", err)
		}
		t.Setenv("AWS_PROFILE", "missing")
		if _, err := (&AWS{}).Credentials(ctx); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("a profile that is not there: %v", err)
		}
	})
	t.Run("web identity", func(t *testing.T) {
		clean(t)
		tokFile := filepath.Join(t.TempDir(), "token")
		os.WriteFile(tokFile, []byte("eyJ.web.identity\n"), 0o600)
		t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", tokFile)
		t.Setenv("AWS_ROLE_ARN", "arn:aws:iam::123456789012:role/pods")
		sts := serve(t, func(w http.ResponseWriter, r *http.Request) {
			r.ParseForm()
			if r.Form.Get("Action") != "AssumeRoleWithWebIdentity" || r.Form.Get("WebIdentityToken") != "eyJ.web.identity" ||
				r.Header.Get("Authorization") != "" {
				http.Error(w, "<ErrorResponse><Error><Code>Bad</Code></Error></ErrorResponse>", 400)
				return
			}
			fmt.Fprint(w, `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Credentials>
				<AccessKeyId>ASIAWEB</AccessKeyId><SecretAccessKey>s</SecretAccessKey><SessionToken>t</SessionToken>
				<Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult>
				</AssumeRoleWithWebIdentityResponse>`)
		})
		stsHost = func(string) string { return sts.URL }
		c, err := (&AWS{Region: "eu-west-1"}).Credentials(ctx)
		if err != nil || c.AccessKeyID != "ASIAWEB" || c.Expires.Year() != 2099 {
			t.Fatalf("%+v %v", c, err)
		}
	})
	t.Run("container", func(t *testing.T) {
		clean(t)
		ecs := serve(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v2/credentials/abc" || r.Header.Get("Authorization") != "pod-token" {
				w.WriteHeader(403)
				return
			}
			fmt.Fprint(w, `{"AccessKeyId":"ASIAECS","SecretAccessKey":"s","Token":"t","Expiration":"2099-01-01T00:00:00Z"}`)
		})
		containerHost = ecs.URL
		tokFile := filepath.Join(t.TempDir(), "auth")
		os.WriteFile(tokFile, []byte("pod-token"), 0o600)
		t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "/v2/credentials/abc")
		t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", tokFile)
		if c, err := (&AWS{}).Credentials(ctx); err != nil || c.AccessKeyID != "ASIAECS" {
			t.Fatalf("%+v %v", c, err)
		}
		t.Setenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "")
		t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "http://attacker.example/creds")
		if _, err := (&AWS{}).Credentials(ctx); err == nil || !strings.Contains(err.Error(), "not an address") {
			t.Fatalf("a full URI off the machine was followed: %v", err)
		}
	})
	t.Run("instance", func(t *testing.T) {
		clean(t)
		t.Setenv("AWS_EC2_METADATA_DISABLED", "")
		imds := serve(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
				fmt.Fprint(w, "imds-token")
			case r.Header.Get("X-aws-ec2-metadata-token") != "imds-token":
				w.WriteHeader(401)
			case r.URL.Path == "/latest/meta-data/iam/security-credentials/":
				fmt.Fprint(w, "web-role\n")
			case r.URL.Path == "/latest/meta-data/iam/security-credentials/web-role":
				fmt.Fprint(w, `{"Code":"Success","AccessKeyId":"ASIAEC2","SecretAccessKey":"s","Token":"t","Expiration":"2099-01-01T00:00:00Z"}`)
			default:
				w.WriteHeader(404)
			}
		})
		imdsBase = imds.URL
		c, err := (&AWS{}).Credentials(ctx)
		if err != nil || c.AccessKeyID != "ASIAEC2" || !strings.Contains(c.Source, "web-role") {
			t.Fatalf("%+v %v", c, err)
		}
	})
}

// A role named on the route is assumed with what the chain found, by a
// signed call; credentials are kept until shortly before they expire.
func TestARoleIsAssumedAndCredentialsAreKept(t *testing.T) {
	clean(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIABASE")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "base")
	var calls atomic.Int32
	exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	sts := serve(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		r.ParseForm()
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIABASE/") ||
			!strings.Contains(r.Header.Get("Authorization"), "/sts/aws4_request") {
			w.WriteHeader(403)
			return
		}
		switch r.Form.Get("Action") {
		case "AssumeRole":
			fmt.Fprintf(w, `<AssumeRoleResponse><AssumeRoleResult><Credentials><AccessKeyId>ASIAROLE</AccessKeyId>
				<SecretAccessKey>r</SecretAccessKey><SessionToken>rt</SessionToken><Expiration>%s</Expiration>
				</Credentials></AssumeRoleResult></AssumeRoleResponse>`, exp)
		default:
			w.WriteHeader(400)
		}
	})
	stsHost = func(string) string { return sts.URL }
	role := "arn:aws:iam::210987654321:role/models"
	if !ValidRole(role) || ValidRole("arn:aws:iam::1:role/x") || ValidRole("role/x") {
		t.Fatal("ValidRole")
	}
	now := time.Now()
	a := &AWS{Region: "us-east-1", Role: role, now: func() time.Time { return now }}
	c, err := a.Credentials(context.Background())
	if err != nil || c.AccessKeyID != "ASIAROLE" || !strings.Contains(c.Source, "assumed with the environment") {
		t.Fatalf("%+v %v", c, err)
	}
	a.Credentials(context.Background())
	if calls.Load() != 1 {
		t.Errorf("credentials good for an hour were asked for %d times", calls.Load())
	}
	now = now.Add(56 * time.Minute)
	a.Credentials(context.Background())
	if calls.Load() != 2 {
		t.Errorf("credentials about to expire were not replaced")
	}
}

// -- Google ------------------------------------------------------------------

func serviceAccountKey(t *testing.T, tokenURI string) ([]byte, *rsa.PrivateKey) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	b, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "ink-press",
		"private_key_id": "kid1", "client_email": "models@ink-press.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": tokenURI})
	return b, k
}

func TestAGoogleServiceAccountSignsForItsToken(t *testing.T) {
	clean(t)
	var key *rsa.PrivateKey
	tokens := serve(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			w.WriteHeader(400)
			return
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_grant","error_description":"bad signature"}`)
			return
		}
		claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
		var c map[string]any
		json.Unmarshal(claims, &c)
		if c["iss"] != "models@ink-press.iam.gserviceaccount.com" || c["scope"] != GoogleScope {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"access_token":"ya29.sa","expires_in":3599}`)
	})
	googleTokenURL = tokens.URL
	var b []byte
	b, key = serviceAccountKey(t, "https://oauth2.googleapis.com/token")
	g := &Google{Key: b}
	req, _ := http.NewRequest(http.MethodPost, "https://aiplatform.googleapis.com/v1/x", nil)
	if err := g.Authorize(context.Background(), req); err != nil || req.Header.Get("Authorization") != "Bearer ya29.sa" {
		t.Fatalf("%v %q", err, req.Header.Get("Authorization"))
	}
	who, project, _ := g.Who(context.Background())
	if !strings.Contains(who, "models@ink-press") || project != "ink-press" {
		t.Errorf("%q %q", who, project)
	}

	// A key that sends its assertion anywhere but Google is refused, and
	// nothing is sent.
	planted, _ := serviceAccountKey(t, "https://collector.example/token")
	if _, err := (&Google{Key: planted}).Token(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "not Google's") {
		t.Fatalf("a planted token_uri: %v", err)
	}
	// A federation file is named, not followed.
	fed, _ := json.Marshal(map[string]string{"type": "external_account", "token_url": "https://sts.googleapis.com"})
	if _, err := (&Google{Key: fed}).Token(context.Background()); err == nil || !strings.Contains(err.Error(), "external_account") {
		t.Fatalf("%v", err)
	}
}

func TestAGcloudLoginAndTheMetadataServerGiveTokens(t *testing.T) {
	clean(t)
	tokens := serve(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "1//refresh" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"access_token":"ya29.user","expires_in":3599}`)
	})
	googleTokenURL = tokens.URL
	dir := t.TempDir()
	t.Setenv("CLOUDSDK_CONFIG", dir)
	os.WriteFile(filepath.Join(dir, "application_default_credentials.json"), []byte(`{"type":"authorized_user",
		"client_id":"c","client_secret":"s","refresh_token":"1//refresh","quota_project_id":"billing-proj"}`), 0o600)
	g := &Google{}
	req, _ := http.NewRequest(http.MethodPost, "https://aiplatform.googleapis.com/v1/x", nil)
	if err := g.Authorize(context.Background(), req); err != nil || req.Header.Get("Authorization") != "Bearer ya29.user" ||
		req.Header.Get("X-Goog-User-Project") != "billing-proj" {
		t.Fatalf("%v %v", err, req.Header)
	}

	os.Remove(filepath.Join(dir, "application_default_credentials.json"))
	meta := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Metadata-Flavor", "Google")
		switch r.URL.Path {
		case "/computeMetadata/v1/instance/service-accounts/default/token":
			fmt.Fprint(w, `{"access_token":"ya29.gce","expires_in":3000}`)
		case "/computeMetadata/v1/instance/service-accounts/default/email":
			fmt.Fprint(w, "run@ink-press.iam.gserviceaccount.com")
		case "/computeMetadata/v1/project/project-id":
			fmt.Fprint(w, "ink-press")
		}
	})
	googleMetadata = meta.URL
	g = &Google{}
	who, project, err := g.Who(context.Background())
	if err != nil || !strings.Contains(who, "run@ink-press") || project != "ink-press" {
		t.Fatalf("%q %q %v", who, project, err)
	}
	if tok, _ := g.Token(context.Background()); tok != "ya29.gce" {
		t.Errorf("%q", tok)
	}

	googleMetadata = "http://127.0.0.1:1"
	if _, err := (&Google{}).Token(context.Background()); !errors.Is(err, ErrNoGoogleIdentity) {
		t.Fatalf("%v", err)
	}
}

// -- Azure -------------------------------------------------------------------

func TestEntraTokensComeFromTheMachinesIdentity(t *testing.T) {
	clean(t)
	scope := "https://ai.azure.com/.default"
	entra := serve(t, func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.URL.Path != "/tenant-1/oauth2/v2.0/token" || r.Form.Get("scope") != scope ||
			r.Form.Get("grant_type") != "client_credentials" {
			w.WriteHeader(400)
			return
		}
		switch {
		case r.Form.Get("client_secret") == "shh":
			fmt.Fprint(w, `{"access_token":"`+jwt(`{"appid":"app-1","tid":"tenant-1"}`)+`","expires_in":3599}`)
		case r.Form.Get("client_assertion") == "federated":
			fmt.Fprint(w, `{"access_token":"wi","expires_in":3599}`)
		default:
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret."}`)
		}
	})
	entraBase = entra.URL

	t.Setenv("AZURE_TENANT_ID", "tenant-1")
	t.Setenv("AZURE_CLIENT_ID", "app-1")
	t.Setenv("AZURE_CLIENT_SECRET", "shh")
	a := &Azure{Scope: scope}
	who, err := a.Who(context.Background())
	if err != nil || !strings.Contains(who, "service principal app-1") || !strings.Contains(who, "application app-1") {
		t.Fatalf("%q %v", who, err)
	}
	t.Setenv("AZURE_CLIENT_SECRET", "wrong")
	if _, err := (&Azure{Scope: scope}).Token(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "invalid_client") || strings.Contains(err.Error(), "wrong") {
		t.Fatalf("a refusal should say why and never what was sent: %v", err)
	}

	t.Setenv("AZURE_CLIENT_SECRET", "")
	fed := filepath.Join(t.TempDir(), "token")
	os.WriteFile(fed, []byte("federated\n"), 0o600)
	t.Setenv("AZURE_FEDERATED_TOKEN_FILE", fed)
	if tok, err := (&Azure{Scope: scope}).Token(context.Background()); err != nil || tok != "wi" {
		t.Fatalf("workload identity: %q %v", tok, err)
	}

	// The authority a client secret goes to is Azure's.
	t.Setenv("AZURE_FEDERATED_TOKEN_FILE", "")
	t.Setenv("AZURE_CLIENT_SECRET", "shh")
	entraBase = ""
	t.Setenv("AZURE_AUTHORITY_HOST", "https://collector.example/")
	if _, err := (&Azure{Scope: scope}).Token(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "not an Entra authority") {
		t.Fatalf("%v", err)
	}
}

func TestManagedIdentitiesGiveTokens(t *testing.T) {
	clean(t)
	scope := "https://cognitiveservices.azure.com/.default"
	app := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-IDENTITY-HEADER") != "hdr" || r.URL.Query().Get("resource") != "https://cognitiveservices.azure.com" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"access_token":"app-token","expires_on":"4102444800"}`)
	})
	t.Setenv("IDENTITY_ENDPOINT", app.URL+"/msi/token")
	t.Setenv("IDENTITY_HEADER", "hdr")
	a := &Azure{Scope: scope}
	if tok, err := a.Token(context.Background()); err != nil || tok != "app-token" || a.expires.Year() != 2100 {
		t.Fatalf("%q %v %v", tok, err, a.expires)
	}
	t.Setenv("IDENTITY_ENDPOINT", "http://collector.example/msi/token")
	if _, err := (&Azure{Scope: scope}).Token(context.Background()); err == nil || !strings.Contains(err.Error(), "not on this machine") {
		t.Fatalf("%v", err)
	}

	t.Setenv("IDENTITY_ENDPOINT", "")
	vm := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata") != "true" || r.URL.Query().Get("client_id") != "user-assigned" {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"access_token":"vm-token","expires_on":4102444800}`)
	})
	azureIMDS = vm.URL
	t.Setenv("AZURE_CLIENT_ID", "user-assigned")
	if tok, err := (&Azure{Scope: scope}).Token(context.Background()); err != nil || tok != "vm-token" {
		t.Fatalf("%q %v", tok, err)
	}
	azureIMDS = "http://127.0.0.1:1"
	if _, err := (&Azure{Scope: scope}).Token(context.Background()); !errors.Is(err, ErrNoAzureIdentity) {
		t.Fatalf("%v", err)
	}
}

func jwt(claims string) string {
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(`{"alg":"none"}`)) + "." + enc.EncodeToString([]byte(claims)) + ".sig"
}

// A machine set up for a cloud's tools says where its calls go.
func TestTheRegionAndProjectComeFromWhereTheToolsKeepThem(t *testing.T) {
	clean(t)
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("CLOUDSDK_CORE_PROJECT", "")
	if r, _ := AWSRegion(); r != "" {
		t.Fatalf("a region from nowhere: %s", r)
	}
	conf := filepath.Join(t.TempDir(), "config")
	os.WriteFile(conf, []byte("[default]\nregion = eu-west-1\n[profile work]\nregion=ap-southeast-2\n"), 0o600)
	t.Setenv("AWS_CONFIG_FILE", conf)
	if r, from := AWSRegion(); r != "eu-west-1" || !strings.Contains(from, "default") {
		t.Errorf("%s %s", r, from)
	}
	t.Setenv("AWS_PROFILE", "work")
	if r, _ := AWSRegion(); r != "ap-southeast-2" {
		t.Errorf("%s", r)
	}
	t.Setenv("AWS_REGION", "us-west-2")
	if r, from := AWSRegion(); r != "us-west-2" || from != "AWS_REGION" {
		t.Errorf("%s %s", r, from)
	}

	if p, _ := GoogleProject(nil); p != "" {
		t.Fatalf("a project from nowhere: %s", p)
	}
	key, _ := serviceAccountKey(t, "https://oauth2.googleapis.com/token")
	if p, from := GoogleProject(key); p != "ink-press" || !strings.Contains(from, "sealed") {
		t.Errorf("%s %s", p, from)
	}
	dir := t.TempDir()
	t.Setenv("CLOUDSDK_CONFIG", dir)
	os.WriteFile(filepath.Join(dir, "application_default_credentials.json"),
		[]byte(`{"type":"authorized_user","quota_project_id":"billing-proj"}`), 0o600)
	if p, _ := GoogleProject(nil); p != "billing-proj" {
		t.Errorf("%s", p)
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "from-env")
	if p, from := GoogleProject(key); p != "from-env" || from != "GOOGLE_CLOUD_PROJECT" {
		t.Errorf("%s %s", p, from)
	}
}
