SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

GO_ENV=		CGO_ENABLED=0
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean readmark.svc readmark.ctl

all: readmark.svc readmark.ctl

readmark.svc:
	$(GO_ENV) go build $(GO_LDFLAGS) -o readmark.svc .

readmark.ctl:
	$(GO_ENV) go build $(GO_LDFLAGS) -o readmark.ctl ./cmd/readmark.ctl

test:
	$(GO_ENV) go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 readmark.svc $(BBSHOME)/bin/
	install -c -m 755 readmark.ctl $(BBSHOME)/bin/

clean:
	rm -f readmark.svc readmark.ctl
