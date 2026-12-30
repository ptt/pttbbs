SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"

.PHONY: all constants test install clean gem.svc gem.ctl

all: gem.svc gem.ctl

constants:
	$(MAKE) -C $(SRCROOT)/site/siteconst

gem.svc: constants
	$(GO_ENV) go build -o gem.svc .

gem.ctl: constants
	$(GO_ENV) go build -o gem.ctl ./cmd/gem.ctl

test: constants
	$(GO_ENV) go test -v ./...
	cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test -v ./service/gem/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 gem.svc $(BBSHOME)/bin/
	install -c -m 755 gem.ctl $(BBSHOME)/bin/

clean:
	rm -f gem.svc gem.ctl
