SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean stash.svc stash.ctl

# stash.ctl here is the standalone bof build; service/stash installs the site one.
all: stash.svc stash.ctl

stash.svc:
	go build $(GO_LDFLAGS) -o stash.svc .

stash.ctl:
	go build $(GO_LDFLAGS) -o stash.ctl ./cmd/stash.ctl

test:
	go test ./...

install: stash.svc
	install -d $(BBSHOME)/bin/
	install -c -m 755 stash.svc $(BBSHOME)/bin/

clean:
	rm -f stash.svc stash.ctl
