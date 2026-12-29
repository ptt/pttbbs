SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean svc.ctl

all: svc.ctl

svc.ctl:
	CGO_ENABLED=0 go build $(GO_LDFLAGS) -o svc.ctl .

test:
	CGO_ENABLED=0 go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 svc.ctl $(BBSHOME)/bin/

clean:
	rm -f svc.ctl
