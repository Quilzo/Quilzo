module github.com/quilzo/quilzo

go 1.27

// The toolchain is the entire supply chain here.
//
// go.mod has no require block, so the standard library is the only
// dependency this program has — which makes the Go release it is built
// with the whole of what a vulnerability scanner has to look at. Pinned to
// a floor rather than left to whatever is installed: govulncheck found
// eight reachable standard-library vulnerabilities on 1.26.4, all fixed in
// 1.26.6, and a bare "go 1.27" reads as 1.27.0 to a scanner.
//
// This project was pinned to 1.24 until August 2026. Go 1.24 reached end
// of life on 10 February 2026 and receives no security patches at all, so
// every released binary carried 29 known standard-library CVEs with no
// path to a fix. That is the cost of the zero-dependency argument being
// true: there is one dependency, and it has to be current.
//
// 1.27.3 because govulncheck found GO-2026-6809 on 21 October 2026:
// crypto/x509 still trusted intermediate certificates known to be
// compromised, reachable through every outbound TLS connection this program
// makes (model calls, single sign-on, webhooks, federation), fixed in
// 1.27.3. 1.27.2 had fixed twelve found in 1.27.0, among them two in
// html/template, which renders every admin screen.
//
// 1.27.4 because govulncheck found GO-2026-6859 on 12 November 2026: an
// HTTP/1 server crash from a MaxBytesReader header race in net/http,
// reachable through every server this program runs (admin, site, MCP
// endpoint, SSF receiver) and its outbound client, fixed in 1.27.4.
//
// 1.27.5 because govulncheck found six on 12 December 2026, all reached
// from this program's own code and fixed in 1.27.5: GO-2026-7049, an
// HTTP/2 connection through an HTTPS proxy pooled under the target's
// authority, and GO-2026-7051, CPU spent on IDNA, both through every
// outbound call (fetch, the outpost's delivery); GO-2026-7052, in the
// HTTP/2 client the agent box's proxy forwards through; GO-2026-7039 and
// -7037, in the multipart and media-type parsing every upload reads; and
// GO-2026-7038, memory held by unused errors decoding JSON, which every
// model reply is.
toolchain go1.27.5
