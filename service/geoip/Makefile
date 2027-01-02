SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean geoip.svc geoip.ctl

all: geoip.svc geoip.ctl

geoip.svc:
	go build $(GO_LDFLAGS) -o geoip.svc .

geoip.ctl:
	go build $(GO_LDFLAGS) -o geoip.ctl ./cmd/geoip.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 geoip.svc geoip.ctl $(BBSHOME)/bin/

clean:
	rm -f geoip.svc geoip.ctl
