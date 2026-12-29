SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean stash.svc stash.ctl

all: stash.svc stash.ctl

stash.svc:
	go build $(GO_LDFLAGS) -o stash.svc .

stash.ctl:
	go build $(GO_LDFLAGS) -o stash.ctl ./cmd/stash.ctl

test:
	go test ./...
	cd $(ABS_SRCROOT)/bof && go test ./service/stash/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 stash.svc $(BBSHOME)/bin/
	install -c -m 755 stash.ctl $(BBSHOME)/bin/

clean:
	rm -rf stash.svc stash.ctl
