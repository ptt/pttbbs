SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean poll.svc

all: poll.svc

poll.svc:
	go build $(GO_LDFLAGS) -o poll.svc .

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/ $(BBSHOME)/etc/
	install -c -m 755 poll.svc $(BBSHOME)/bin/
	[ -f $(BBSHOME)/etc/poll.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/poll.svc.conf $(BBSHOME)/etc/poll.svc.conf

clean:
	rm -f poll.svc
