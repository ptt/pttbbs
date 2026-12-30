SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

# readmark.svc reads the SHM of the BBS (libcmbbs).
GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all constants test install clean readmark.svc readmark.ctl

all: readmark.svc readmark.ctl

constants:
	$(MAKE) -C $(SRCROOT)/site/siteconst

readmark.svc: constants
	$(GO_ENV) go build $(GO_LDFLAGS) -o readmark.svc .

readmark.ctl: constants
	$(GO_ENV) go build $(GO_LDFLAGS) -o readmark.ctl ./cmd/readmark.ctl

test: constants
	$(GO_ENV) go test ./...
	cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test ./service/readmark/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 readmark.svc $(BBSHOME)/bin/
	install -c -m 755 readmark.ctl $(BBSHOME)/bin/
	install -d $(BBSHOME)/etc/
	[ -f $(BBSHOME)/etc/readmark.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/readmark.svc.conf $(BBSHOME)/etc/readmark.svc.conf

clean:
	rm -f readmark.svc readmark.ctl
