SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean stash.ctl

all: stash.ctl

stash.ctl:
	go build $(GO_LDFLAGS) -o stash.ctl ./cmd/stash.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 stash.ctl $(BBSHOME)/bin/

clean:
	rm -rf stash.ctl
