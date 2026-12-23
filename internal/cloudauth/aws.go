// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package cloudauth

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// AWS: Signature Version 4, and the credentials the AWS SDKs find by
// themselves.
//
// A model on Bedrock is reached with a Bedrock API key or with AWS
// credentials, and the credentials are what an organisation that runs on
// AWS already has: a role on the instance, the task or the pod; a profile
// on a laptop. Asking such an organisation to mint a long-lived key, paste
// it in and rotate it by hand is the step that makes "connect Bedrock" a
// ticket instead of a setting, and the key is a secret the role never was.
//
// So the chain is the SDKs' own, in their order: the environment; a profile
// in ~/.aws; a web identity (EKS's IRSA); the container's endpoint (ECS,
// EKS Pod Identity); the instance's metadata (EC2, IMDSv2). A route may name
// a role to assume on top, for a model in another account. What is not read
// is said by name: a profile that signs in with SSO or a credential process
// runs a program, and this server runs none.

// AWSCredentials are one set of AWS credentials.
type AWSCredentials struct {
	AccessKeyID, SecretAccessKey, SessionToken string
	// Expires is when they stop working; zero is never.
	Expires time.Time
	// Source is where they came from, in words, and never their value.
	Source string
}

// SignV4 signs a request with AWS Signature Version 4, for service in
// region, over body. It signs the host, the content type and every x-amz-
// header, which every call here sets before it is signed; a header set
// afterwards is sent unsigned and does not break the signature.
func SignV4(req *http.Request, body []byte, c AWSCredentials, region, service string, now time.Time) {
	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	if c.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", c.SessionToken)
	}
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}

	names := []string{"host"}
	values := map[string]string{"host": host}
	for k, vs := range req.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			names = append(names, lk)
			trimmed := make([]string, len(vs))
			for i, v := range vs {
				trimmed[i] = strings.Join(strings.Fields(v), " ")
			}
			values[lk] = strings.Join(trimmed, ",")
		}
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, n := range names {
		canonHeaders.WriteString(n + ":" + values[n] + "\n")
	}
	signed := strings.Join(names, ";")

	sum := sha256.Sum256(body)
	canonical := strings.Join([]string{
		req.Method,
		canonicalURI(req.URL),
		canonicalQuery(req.URL),
		canonHeaders.String(),
		signed,
		hex.EncodeToString(sum[:]),
	}, "\n")
	scope := date + "/" + region + "/" + service + "/aws4_request"
	creq := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(creq[:])

	k := hmacSHA256([]byte("AWS4"+c.SecretAccessKey), date)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKeyID+"/"+scope+
		", SignedHeaders="+signed+", Signature="+sig)
}

func hmacSHA256(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

// canonicalURI is the path as SigV4 reads it: the path as sent, each
// segment encoded again, which every service but S3 asks for.
func canonicalURI(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		return "/"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = uriEncode(s)
	}
	return strings.Join(segs, "/")
}

// canonicalQuery is the query sorted by name and then value, each encoded.
func canonicalQuery(u *url.URL) string {
	q := u.Query()
	var pairs []string
	for k, vs := range q {
		for _, v := range vs {
			pairs = append(pairs, uriEncode(k)+"="+uriEncode(v))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// uriEncode encodes everything but RFC 3986's unreserved characters, as
// SigV4 does.
func uriEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// -- the credential chain ----------------------------------------------------

// AWS finds and keeps the credentials one route signs with.
type AWS struct {
	// Region is the route's, for STS.
	Region string
	// Role, when set, is assumed with what the chain finds: a model in
	// another account.
	Role string

	mu    sync.Mutex
	creds AWSCredentials
	now   func() time.Time
}

// refreshBefore is how long before credentials expire they are replaced.
const refreshBefore = 5 * time.Minute

var reRoleARN = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]{1,512}$`)

// ValidRole says whether s is an IAM role's ARN.
func ValidRole(s string) bool { return reRoleARN.MatchString(s) }

func (a *AWS) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// Credentials are the current credentials, found or refreshed as needed.
func (a *AWS) Credentials(ctx context.Context) (AWSCredentials, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.creds.AccessKeyID != "" && (a.creds.Expires.IsZero() || a.clock().Add(refreshBefore).Before(a.creds.Expires)) {
		return a.creds, nil
	}
	c, err := awsChain(ctx, a.Region)
	if err != nil {
		return AWSCredentials{}, err
	}
	if a.Role != "" {
		if c, err = assumeRole(ctx, c, a.Region, a.Role, a.clock()); err != nil {
			return AWSCredentials{}, err
		}
	}
	a.creds = c
	return c, nil
}

// Sign signs a request for service with the current credentials.
func (a *AWS) Sign(ctx context.Context, req *http.Request, body []byte, service string) error {
	c, err := a.Credentials(ctx)
	if err != nil {
		return err
	}
	SignV4(req, body, c, a.Region, service, a.clock())
	return nil
}

// Who is the identity the credentials are, as STS says: an ARN, and where
// the credentials came from.
func (a *AWS) Who(ctx context.Context) (string, error) {
	c, err := a.Credentials(ctx)
	if err != nil {
		return "", err
	}
	var out struct {
		Arn string `xml:"GetCallerIdentityResult>Arn"`
	}
	if err := stsCall(ctx, c, a.Region, url.Values{"Action": {"GetCallerIdentity"}, "Version": {"2011-06-15"}},
		a.clock(), &out); err != nil {
		return "", err
	}
	return out.Arn + ", from " + c.Source, nil
}

// ErrNoAWSIdentity is that no credentials were found anywhere the chain
// looks.
var ErrNoAWSIdentity = errors.New("no AWS identity here: give this machine one (a role on its " +
	"instance, task or pod; AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY; or a profile in " +
	"~/.aws/credentials), or use a Bedrock API key instead")

// awsChain is the SDKs' default chain, in their order.
func awsChain(ctx context.Context, region string) (AWSCredentials, error) {
	if id, secret := os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY"); id != "" && secret != "" {
		return AWSCredentials{AccessKeyID: id, SecretAccessKey: secret,
			SessionToken: os.Getenv("AWS_SESSION_TOKEN"), Source: "the environment"}, nil
	}
	if c, ok, err := awsProfile(); ok || err != nil {
		return c, err
	}
	if file, role := os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"), os.Getenv("AWS_ROLE_ARN"); file != "" && role != "" {
		return webIdentity(ctx, region, file, role)
	}
	if c, ok, err := awsContainer(ctx); ok || err != nil {
		return c, err
	}
	if !strings.EqualFold(os.Getenv("AWS_EC2_METADATA_DISABLED"), "true") {
		if c, ok, err := awsInstance(ctx); ok || err != nil {
			return c, err
		}
	}
	return AWSCredentials{}, ErrNoAWSIdentity
}

// awsProfile reads the named profile's keys from the shared files.
func awsProfile() (AWSCredentials, bool, error) {
	name := os.Getenv("AWS_PROFILE")
	explicit := name != ""
	if name == "" {
		name = "default"
	}
	home, _ := os.UserHomeDir()
	credFile := firstNonEmpty(os.Getenv("AWS_SHARED_CREDENTIALS_FILE"), filepath.Join(home, ".aws", "credentials"))
	confFile := firstNonEmpty(os.Getenv("AWS_CONFIG_FILE"), filepath.Join(home, ".aws", "config"))
	for _, f := range []struct{ path, section string }{
		{credFile, name},
		{confFile, map[bool]string{true: "default", false: "profile " + name}[name == "default"]},
	} {
		kv, ok := iniSection(f.path, f.section)
		if !ok {
			continue
		}
		if kv["aws_access_key_id"] != "" && kv["aws_secret_access_key"] != "" {
			return AWSCredentials{AccessKeyID: kv["aws_access_key_id"], SecretAccessKey: kv["aws_secret_access_key"],
				SessionToken: kv["aws_session_token"], Source: "profile " + name + " in " + f.path}, true, nil
		}
		for _, k := range []string{"sso_session", "sso_start_url", "credential_process", "role_arn"} {
			if kv[k] != "" {
				return AWSCredentials{}, true, fmt.Errorf("profile %s signs in with %s, which runs or "+
					"needs a program this server does not run: export its credentials "+
					"(aws configure export-credentials --profile %s --format env), give the "+
					"route a role to assume, or use a Bedrock API key", name, k, name)
			}
		}
	}
	if explicit {
		return AWSCredentials{}, true, fmt.Errorf("AWS_PROFILE is %s, and no profile of that name has keys in %s or %s",
			name, credFile, confFile)
	}
	return AWSCredentials{}, false, nil
}

// iniSection reads one [section] of an AWS shared file.
func iniSection(path, section string) (map[string]string, bool) {
	f, err := atomicfile.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var kv map[string]string
	in := false
	sc := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			in = strings.TrimSpace(line[1:len(line)-1]) == section
			if in && kv == nil {
				kv = map[string]string{}
			}
			continue
		}
		if !in {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			kv[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return kv, kv != nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// -- STS ---------------------------------------------------------------------

// stsHost is STS's regional host; a test points it elsewhere.
var stsHost = func(region string) string { return "https://sts." + region + ".amazonaws.com" }

// stsCredentials are what AssumeRole and AssumeRoleWithWebIdentity return.
type stsCredentials struct {
	AccessKeyID     string `xml:"AccessKeyId"`
	SecretAccessKey string `xml:"SecretAccessKey"`
	SessionToken    string `xml:"SessionToken"`
	Expiration      string `xml:"Expiration"`
}

func (s stsCredentials) creds(source string) (AWSCredentials, error) {
	exp, err := time.Parse(time.RFC3339, s.Expiration)
	if err != nil || s.AccessKeyID == "" || s.SecretAccessKey == "" {
		return AWSCredentials{}, errors.New("STS answered without credentials")
	}
	return AWSCredentials{AccessKeyID: s.AccessKeyID, SecretAccessKey: s.SecretAccessKey,
		SessionToken: s.SessionToken, Expires: exp, Source: source}, nil
}

// stsCall posts a signed STS query and decodes the answer; c empty sends it
// unsigned, which AssumeRoleWithWebIdentity is.
func stsCall(ctx context.Context, c AWSCredentials, region string, form url.Values, now time.Time, out any) error {
	if region == "" {
		region = "us-east-1"
	}
	body := []byte(form.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, stsHost(region)+"/", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	if c.AccessKeyID != "" {
		SignV4(req, body, c, region, "sts", now)
	}
	resp, err := tokenClient.Do(req)
	if err != nil {
		return fmt.Errorf("STS: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code    string `xml:"Error>Code"`
			Message string `xml:"Error>Message"`
		}
		_ = xml.Unmarshal(b, &e)
		return fmt.Errorf("STS %s refused (%d %s): %s", form.Get("Action"), resp.StatusCode, e.Code, e.Message)
	}
	return xml.Unmarshal(b, out)
}

// assumeRole assumes role with c.
func assumeRole(ctx context.Context, c AWSCredentials, region, role string, now time.Time) (AWSCredentials, error) {
	var out struct {
		C stsCredentials `xml:"AssumeRoleResult>Credentials"`
	}
	if err := stsCall(ctx, c, region, url.Values{"Action": {"AssumeRole"}, "Version": {"2011-06-15"},
		"RoleArn": {role}, "RoleSessionName": {"quilzo"}, "DurationSeconds": {"3600"}}, now, &out); err != nil {
		return AWSCredentials{}, err
	}
	return out.C.creds(role + ", assumed with " + c.Source)
}

// webIdentity exchanges the token in file for the role's credentials.
func webIdentity(ctx context.Context, region, file, role string) (AWSCredentials, error) {
	tok, err := atomicfile.Read(file)
	if err != nil {
		return AWSCredentials{}, fmt.Errorf("AWS_WEB_IDENTITY_TOKEN_FILE: %w", err)
	}
	session := firstNonEmpty(os.Getenv("AWS_ROLE_SESSION_NAME"), "quilzo")
	var out struct {
		C stsCredentials `xml:"AssumeRoleWithWebIdentityResult>Credentials"`
	}
	if err := stsCall(ctx, AWSCredentials{}, region, url.Values{"Action": {"AssumeRoleWithWebIdentity"},
		"Version": {"2011-06-15"}, "RoleArn": {role}, "RoleSessionName": {session},
		"WebIdentityToken": {strings.TrimSpace(string(tok))}}, time.Now(), &out); err != nil {
		return AWSCredentials{}, err
	}
	return out.C.creds("the web identity for " + role)
}

// -- the container and the instance ------------------------------------------

// containerHost and imdsBase are where the container's and the instance's
// credentials are; a test points them elsewhere.
var (
	containerHost = "http://169.254.170.2"
	imdsBase      = "http://169.254.169.254"
)

// awsContainer reads the credentials ECS or EKS Pod Identity serves.
func awsContainer(ctx context.Context) (AWSCredentials, bool, error) {
	var u string
	switch rel, full := os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"), os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI"); {
	case rel != "":
		u = containerHost + rel
	case full != "":
		pu, err := url.Parse(full)
		if err != nil || !containerAddress(pu) {
			return AWSCredentials{}, true, fmt.Errorf("AWS_CONTAINER_CREDENTIALS_FULL_URI is not an address "+
				"credentials are served from (this machine, or 169.254.170.2 or 169.254.170.23): %s", full)
		}
		u = full
	default:
		return AWSCredentials{}, false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return AWSCredentials{}, true, err
	}
	auth := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN")
	if f := os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"); f != "" {
		b, err := atomicfile.Read(f)
		if err != nil {
			return AWSCredentials{}, true, fmt.Errorf("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE: %w", err)
		}
		auth = strings.TrimSpace(string(b))
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	var out struct {
		AccessKeyID     string `json:"AccessKeyId"`
		SecretAccessKey string `json:"SecretAccessKey"`
		Token           string `json:"Token"`
		Expiration      string `json:"Expiration"`
	}
	if err := getJSON(metadataClient, req, &out); err != nil {
		return AWSCredentials{}, true, fmt.Errorf("the container's credentials: %w", err)
	}
	exp, _ := time.Parse(time.RFC3339, out.Expiration)
	if out.AccessKeyID == "" {
		return AWSCredentials{}, true, errors.New("the container's credential endpoint answered without credentials")
	}
	return AWSCredentials{AccessKeyID: out.AccessKeyID, SecretAccessKey: out.SecretAccessKey,
		SessionToken: out.Token, Expires: exp, Source: "the container's role"}, true, nil
}

// containerAddress is an address the SDKs accept a full credentials URI at.
func containerAddress(u *url.URL) bool {
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	if u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback()) {
		return true
	}
	return ip != nil && (ip.Equal(net.ParseIP("169.254.170.2")) || ip.Equal(net.ParseIP("169.254.170.23")))
}

// awsInstance reads the instance role's credentials through IMDSv2. Not on
// EC2, nothing answers, quickly.
func awsInstance(ctx context.Context) (AWSCredentials, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, imdsBase+"/latest/api/token", nil)
	if err != nil {
		return AWSCredentials{}, false, nil
	}
	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")
	resp, err := metadataClient.Do(req)
	if err != nil {
		return AWSCredentials{}, false, nil
	}
	tok, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return AWSCredentials{}, false, nil
	}
	get := func(path string) ([]byte, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, imdsBase+path, nil)
		if err != nil {
			return nil, err
		}
		r.Header.Set("X-aws-ec2-metadata-token", string(tok))
		resp, err := metadataClient.Do(r)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %d", path, resp.StatusCode)
		}
		return b, nil
	}
	roles, err := get("/latest/meta-data/iam/security-credentials/")
	if err != nil {
		return AWSCredentials{}, true, errors.New("this instance has no role (EC2 instance metadata answered, " +
			"with no IAM role attached)")
	}
	role := strings.TrimSpace(strings.SplitN(string(roles), "\n", 2)[0])
	b, err := get("/latest/meta-data/iam/security-credentials/" + url.PathEscape(role))
	if err != nil {
		return AWSCredentials{}, true, fmt.Errorf("the instance role's credentials: %w", err)
	}
	var out struct {
		Code            string
		AccessKeyID     string `json:"AccessKeyId"`
		SecretAccessKey string
		Token           string
		Expiration      string
	}
	if err := json.Unmarshal(b, &out); err != nil || out.Code != "Success" {
		return AWSCredentials{}, true, fmt.Errorf("the instance role %s answered %q", role, out.Code)
	}
	exp, _ := time.Parse(time.RFC3339, out.Expiration)
	return AWSCredentials{AccessKeyID: out.AccessKeyID, SecretAccessKey: out.SecretAccessKey,
		SessionToken: out.Token, Expires: exp, Source: "the instance role " + role}, true, nil
}
