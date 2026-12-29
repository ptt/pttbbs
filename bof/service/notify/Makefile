SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean notify.svc notify.ctl

all: notify.svc notify.ctl

notify.svc:
	go build $(GO_LDFLAGS) -o notify.svc .

notify.ctl:
	go build $(GO_LDFLAGS) -o notify.ctl ./cmd/notify.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 notify.svc $(BBSHOME)/bin/
	install -c -m 755 notify.ctl $(BBSHOME)/bin/

clean:
	rm -f notify.svc notify.ctl
