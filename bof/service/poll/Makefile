SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean poll.svc poll.ctl

# poll.ctl here is the standalone bof build; service/poll installs the site one.
all: poll.svc poll.ctl

poll.svc:
	go build $(GO_LDFLAGS) -o poll.svc .

poll.ctl:
	go build $(GO_LDFLAGS) -o poll.ctl ./cmd/poll.ctl

test:
	go test ./...

install: poll.svc
	install -d $(BBSHOME)/bin/ $(BBSHOME)/etc/
	install -c -m 755 poll.svc $(BBSHOME)/bin/
	[ -f $(BBSHOME)/etc/poll.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/poll.svc.conf $(BBSHOME)/etc/poll.svc.conf

clean:
	rm -f poll.svc poll.ctl
