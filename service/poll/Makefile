SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean poll.svc poll.ctl

all: poll.svc poll.ctl

poll.svc:
	go build $(GO_LDFLAGS) -o poll.svc .

poll.ctl:
	go build $(GO_LDFLAGS) -o poll.ctl ./cmd/poll.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 poll.svc $(BBSHOME)/bin/
	install -c -m 755 poll.ctl $(BBSHOME)/bin/
	install -d $(BBSHOME)/etc/
	[ -f $(BBSHOME)/etc/poll.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/poll.svc.conf $(BBSHOME)/etc/poll.svc.conf

clean:
	rm -f poll.svc poll.ctl
