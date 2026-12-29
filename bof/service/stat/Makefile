SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean stat.svc stat.ctl

all: stat.svc stat.ctl

stat.svc:
	go build $(GO_LDFLAGS) -o stat.svc .

stat.ctl:
	go build $(GO_LDFLAGS) -o stat.ctl ./cmd/stat.ctl

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 stat.svc stat.ctl $(BBSHOME)/bin/

clean:
	rm -f stat.svc stat.ctl
