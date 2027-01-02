# Whatever go is on PATH. This used to default to one contributor's home
# directory, which worked on exactly one machine and would have failed the
# release workflow on the first tag — where the only symptom is a job that
# cannot find a compiler.
GO ?= go
VERSION ?= dev

# The platforms a release carries. linux/arm64 is not optional any more: a
# large share of server capacity is Graviton and Ampere, and a CMS that ships
# amd64 only is one those operators cross-compile themselves.
# Windows carries a .exe suffix or it is not a program anybody can run.
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64


all: fmt test

fmt:
	$(GO) fmt ./...
	$(GO) vet ./...

# The timeout is longer than go test's ten minutes a package: the command
# line's tests alone take most of that on a quiet machine, and a run that
# outlives the default ends in a panic that reads like a hang.
test:
	$(GO) test -count=1 -timeout=30m ./...

# Quilzo's own code is built small (-l copies no function into another): a tenth
# less to download, and no slower by any measure that rose above the noise.
SMALL = -trimpath -gcflags=github.com/quilzo/quilzo/...=-l

# What `Put it online` puts on somebody's own Cloudflare account, as one file
# of the release. The programs carry its SHA-256 and take no other, so it is
# made before them: `make cloud build-all VERSION=v1.2.3`.
CLOUD = bin/quilzo-cloudflare.tar.gz
CLOUD_DIGEST = $$(cat bin/cloud.digest 2>/dev/null)
FLAGS = -s -w -X main.version=$(VERSION) -X main.cloudDigest=$(CLOUD_DIGEST)

cloud:
	@mkdir -p bin
	$(GO) run ./cloud/build -version $(VERSION) -archive $(CLOUD) > bin/cloud.log
	@tail -1 bin/cloud.log > bin/cloud.digest && cat bin/cloud.log

build:
	$(GO) build $(SMALL) -ldflags="$(FLAGS)" -o bin/quilzo ./cmd/quilzo
	@echo "binary: $$(du -h bin/quilzo | cut -f1)"

# One binary per platform, named so a person downloading can tell which is
# which. CGO is off so these are genuinely static and genuinely
# cross-compiled — with it on, every target but the host needs a toolchain.
build-all:
	@mkdir -p bin
	$(GO) run ./scripts/desktop resource $(VERSION)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		ext=""; [ "$$os" = "windows" ] && ext=".exe"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build $(SMALL) \
			-ldflags="$(FLAGS)" \
			-o bin/quilzo-$$os-$$arch$$ext ./cmd/quilzo || exit 1; \
		echo "  $$os/$$arch  $$(du -h bin/quilzo-$$os-$$arch$$ext | cut -f1)"; \
	done

# What somebody downloads: for each kind of processor a zip with the window
# (Quilzo.exe) and the studio it opens beside it. The window carries the
# SHA-256 of the studio and opens no other, so the studio is made first, and
# is signed first where anybody signs it.
WINDOWS ?= amd64 arm64
windows: windows-studio windows-zip

windows-studio:
	$(GO) run ./scripts/desktop resource $(VERSION)
	@for arch in $(WINDOWS); do \
		mkdir -p bin/windows-$$arch; \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch $(GO) build $(SMALL) -ldflags="$(FLAGS)" \
			-o bin/windows-$$arch/quilzo-studio.exe ./cmd/quilzo || exit 1; \
	done

windows-zip:
	@for arch in $(WINDOWS); do \
		sum=$$(sha256sum bin/windows-$$arch/quilzo-studio.exe | cut -c1-64); \
		CGO_ENABLED=0 GOOS=windows GOARCH=$$arch $(GO) build $(SMALL) \
			-ldflags="-s -w -H windowsgui -X main.version=$(VERSION) -X main.studioSum=$$sum" \
			-o bin/windows-$$arch/Quilzo.exe ./cmd/quilzo-pc || exit 1; \
		$(GO) run ./scripts/desktop zip bin/windows-$$arch bin/quilzo-windows-$$arch.zip || exit 1; \
		ls -l bin/windows-$$arch bin/quilzo-windows-$$arch.zip; \
	done

# The GNU Coding Standards ask for these targets by name, and the reason is
# packaging: a distribution's build recipe runs `make && make check && make
# install DESTDIR=...` and does not read this file first. Missing one means a
# packager writes a bespoke recipe, and a bespoke recipe is one that breaks.
#
# prefix, DESTDIR and the exec/bin split are the standard variables. There is no
# ./configure to set them, because there is nothing to detect: no optional
# libraries, no feature switches, and go.mod has no require block.
prefix ?= /usr/local
exec_prefix ?= $(prefix)
bindir ?= $(exec_prefix)/bin
DESTDIR ?=
INSTALL ?= install
INSTALL_PROGRAM ?= $(INSTALL) -m 0755

install: build
	$(INSTALL) -d "$(DESTDIR)$(bindir)"
	$(INSTALL_PROGRAM) bin/quilzo "$(DESTDIR)$(bindir)/quilzo"
	@echo "installed $(DESTDIR)$(bindir)/quilzo"

uninstall:
	rm -f "$(DESTDIR)$(bindir)/quilzo"

# check is the standard name for what this project already spelled `test`.
# Both, because the muscle memory here is `make test` and a packager's is
# `make check`, and one of them being wrong is a build that looks broken.
check: test

# A source archive, from the committed tree rather than the working one — so a
# release tarball cannot carry somebody's local store or an editor backup.
dist:
	@git archive --format=tar.gz --prefix=quilzo-$(VERSION)/ \
		-o quilzo-$(VERSION).tar.gz HEAD
	@echo "quilzo-$(VERSION).tar.gz  $$(du -h quilzo-$(VERSION).tar.gz | cut -f1)"

distclean: clean
	rm -f quilzo-*.tar.gz

image:
	docker build --build-arg VERSION=$(VERSION) -t quilzo:$(VERSION) .

# The bill of materials is produced BY the binary, not alongside it.
#
# debug.ReadBuildInfo reads what actually went into the artefact, so asking the
# built binary describes the thing being shipped. Generating it from the source
# tree would describe what would be built now, and during an incident the
# question is what is deployed. The binary's own hash goes in the document, so
# the SBOM is tied to an artefact rather than to a version string.
sbom: build
	./bin/quilzo compliance sbom bin/quilzo.cdx.json
	@./bin/quilzo compliance crypto --json > bin/quilzo.crypto.json
	@echo "sbom:   bin/quilzo.cdx.json"
	@echo "crypto: bin/quilzo.crypto.json"

# Everything a release needs, produced from the artefact being released.
#
# Under the Cyber Resilience Act this has to exist before a vulnerability
# report does -- a report has to say what is affected -- and it has to be
# retained for ten years, which a release asset does for free.
release: test sbom build-all
	@cd bin && sha256sum quilzo quilzo-* quilzo.cdx.json quilzo.crypto.json > SHA256SUMS
	@echo
	@echo "release $(VERSION)"
	@sed 's/^/  /' bin/SHA256SUMS

clean:
	rm -rf bin

.PHONY: all fmt test check cloud build build-all windows windows-studio windows-zip image sbom release \
	install uninstall dist clean distclean
