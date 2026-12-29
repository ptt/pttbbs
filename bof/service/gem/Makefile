SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean gem.svc gem.ctl

# Standalone bof builds; service/gem installs the site binaries.
all: gem.svc gem.ctl

gem.svc:
	go build $(GO_LDFLAGS) -o gem.svc .

gem.ctl:
	go build $(GO_LDFLAGS) -o gem.ctl ./cmd/gem.ctl

test:
	go test ./...

install:

clean:
	rm -f gem.svc gem.ctl
