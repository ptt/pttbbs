SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

# bof.svc: the logic of the BBS as a service, on BoF. It speaks UTF-8 only,
# so it links the UTF-8 variant of the libraries (make -C bof utf8: texts in
# memory UTF-8, the files of the site still in their encoding).

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"
GO_ENV=	CC="$(CC)" \
	CGO_CFLAGS="-I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME='\"$(BBSHOME)\"' -DMB_IS_UTF8=1 -DPTT_CGO_DEPS=$$deps -Wno-invalid-source-encoding" \
	CGO_LDFLAGS="-L$(ABS_SRCROOT)/bof -lbof_gateway-utf8 -L$(ABS_SRCROOT)/common/bbs -lcmbbs-utf8 -L$(ABS_SRCROOT)/common/sys -lcmsys-utf8 -L$(ABS_SRCROOT)/common/osdep -losdep-utf8 $(LDLIBS)"
# Go does not watch the C libraries: their hash (taken after libs) in
# CGO_CFLAGS makes it link again.
DEPS=	deps=$$(cat $(ABS_SRCROOT)/pttbbs.conf $(ABS_SRCROOT)/include/*.h \
		$(ABS_SRCROOT)/bof/*-utf8.a $(ABS_SRCROOT)/common/*/*-utf8.a | \
		cksum | cut -d' ' -f1)

.PHONY: all libs test install clean bof.svc bof.ctl

all: bof.svc bof.ctl

libs:
	$(MAKE) -C $(SRCROOT)/bof utf8

bof.svc: libs
	$(DEPS); $(GO_ENV) go build $(GO_LDFLAGS) -o bof.svc .

bof.ctl:
	go build $(GO_LDFLAGS) -o bof.ctl ./cmd/bof.ctl

test: libs
	$(DEPS); $(GO_ENV) go test ./...

install: all
	install -d $(BBSHOME)/bin/ $(BBSHOME)/etc/
	install -c -m 755 bof.svc bof.ctl $(BBSHOME)/bin/
	[ -f $(BBSHOME)/etc/bof.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/bof.svc.conf $(BBSHOME)/etc/bof.svc.conf

clean:
	rm -f bof.svc bof.ctl
