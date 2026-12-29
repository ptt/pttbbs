SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean friend.ctl

all: friend.ctl

friend.ctl:
	go build $(GO_LDFLAGS) -o friend.ctl ./cmd/friend.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 friend.ctl $(BBSHOME)/bin/

clean:
	rm -f friend.ctl
