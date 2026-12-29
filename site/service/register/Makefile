SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="-I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"

.PHONY: all test install clean register.svc register.ctl

all: register.svc register.ctl

register.svc:
	$(GO_ENV) go build -o register.svc .

register.ctl:
	$(GO_ENV) go build -o register.ctl ./cmd/register.ctl

test:
	$(GO_ENV) go test ./...
	cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test ./service/register/...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 register.svc $(BBSHOME)/bin/
	install -c -m 755 register.ctl $(BBSHOME)/bin/
	install -d $(BBSHOME)/etc/
	[ -f $(BBSHOME)/etc/register.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/register.svc.conf $(BBSHOME)/etc/register.svc.conf

clean:
	rm -f register.svc register.ctl
