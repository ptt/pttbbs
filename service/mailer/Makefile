SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"

.PHONY: all constants test install clean mailer.svc mailer.ctl

all: mailer.svc mailer.ctl

constants:
	$(MAKE) -C $(SRCROOT)/site/siteconst

mailer.svc: constants
	$(GO_ENV) go build -o mailer.svc .

mailer.ctl: constants
	$(GO_ENV) go build -o mailer.ctl ./cmd/mailer.ctl

test: constants
	$(GO_ENV) go test -v ./...
	cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test -v ./service/mailer/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 mailer.svc $(BBSHOME)/bin/
	install -c -m 755 mailer.ctl $(BBSHOME)/bin/

clean:
	rm -f mailer.svc mailer.ctl
