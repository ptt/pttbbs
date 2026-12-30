SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

# person.svc reads .PASSWDS and the SHM of the BBS (libcmbbs).
GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean person.svc person.ctl

all: person.svc person.ctl

person.svc:
	$(GO_ENV) go build $(GO_LDFLAGS) -o person.svc .

person.ctl:
	$(GO_ENV) go build $(GO_LDFLAGS) -o person.ctl ./cmd/person.ctl

test:
	$(GO_ENV) go test ./...
	cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test ./service/person/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 person.svc $(BBSHOME)/bin/
	install -c -m 755 person.ctl $(BBSHOME)/bin/
	install -d $(BBSHOME)/etc/
	[ -f $(BBSHOME)/etc/person.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/person.svc.conf $(BBSHOME)/etc/person.svc.conf

clean:
	rm -f person.svc person.ctl
