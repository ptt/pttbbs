SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean readmark.svc readmark.ctl

# Standalone bof builds; the site binaries in service/readmark are installed.
all: readmark.svc readmark.ctl

readmark.svc:
	go build $(GO_LDFLAGS) -o readmark.svc .

readmark.ctl:
	go build $(GO_LDFLAGS) -o readmark.ctl ./cmd/readmark.ctl

test:
	go test ./...

install:

clean:
	rm -f readmark.svc readmark.ctl
