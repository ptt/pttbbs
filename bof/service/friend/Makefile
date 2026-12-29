SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean friend.svc friend.ctl

# friend.svc here is the standalone bof build; service/friend installs the site one.
all: friend.svc friend.ctl

friend.svc:
	go build $(GO_LDFLAGS) -o friend.svc .

friend.ctl:
	go build $(GO_LDFLAGS) -o friend.ctl ./cmd/friend.ctl

test:
	go test ./...

install: friend.ctl
	install -d $(BBSHOME)/bin/
	install -c -m 755 friend.ctl $(BBSHOME)/bin/

clean:
	rm -f friend.svc friend.ctl
