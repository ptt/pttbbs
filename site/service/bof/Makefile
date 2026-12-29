SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

# bof.svc: the logic of the BBS as a service, on BoF. BoF speaks UTF-8
# while the files of the site stay in their storage encoding.

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"
GO_ENV=	CC="$(CC)" \
	CGO_CFLAGS="-I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME='\"$(BBSHOME)\"' -DPTT_CGO_DEPS=$$deps -Wno-invalid-source-encoding -finput-charset=utf8 -fexec-charset=utf8" \
	CGO_LDFLAGS="-L$(ABS_SRCROOT)/bof -lbof_gateway -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep $(LDLIBS)"
# Go does not watch the C libraries: their hash (taken after libs) in
# CGO_CFLAGS makes it link again.
DEPS=	deps=$$(cat $(ABS_SRCROOT)/pttbbs.conf $(ABS_SRCROOT)/include/*.h $(ABS_SRCROOT)/bof/include/*.h \
		$(ABS_SRCROOT)/site/include/*.h \
		$(ABS_SRCROOT)/bof/libbof_gateway.a $(ABS_SRCROOT)/common/*/lib*.a | \
		cksum | cut -d' ' -f1)

# The C side alone, without cgo and the services it asks.
SHIM_TEST=	tests/test_shim
SHIM_DIR=	$(SRCROOT)/bof/service/bof/bbs
SHIM_OBJS=	$(addprefix $(OBJDIR)/bbs/,mail.o post.o shim.o)
SHIM_WRAPS=	StatGetUserDailyMail StatAddUserDailyMail mailbox_create
$(SHIM_OBJS): CFLAGS+= -finput-charset=utf8 -fexec-charset=utf8 -Wno-invalid-source-encoding
$(OBJDIR)/tests/test_shim.o: CFLAGS+= -fexec-charset=utf8

.PHONY: all libs test install clean bof.svc bof.ctl

all: bof.svc bof.ctl

libs:
	$(MAKE) -C $(SRCROOT)/common
	$(MAKE) -C $(SRCROOT)/bof lib
	$(MAKE) -C $(SRCROOT)/site/siteconst
	$(MAKE) -C $(SRCROOT)/site/shm

bof.svc: libs
	$(DEPS); $(GO_ENV) go build $(GO_LDFLAGS) -o bof.svc .

bof.ctl: libs
	go build $(GO_LDFLAGS) -o bof.ctl ./cmd/bof.ctl

$(OBJDIR)/bbs/%.o: $(SHIM_DIR)/%.c | $(GEN_HEADERS)
	@mkdir -p $(@D)
	$(CC) $(CFLAGS) -c $< -o $@

$(SHIM_TEST): $(OBJDIR)/tests/test_shim.o $(SHIM_OBJS) libs
	$(CC) $(CFLAGS) $(filter %.o,$^) -o $@ $(SHIM_WRAPS:%=-Wl,--wrap=%) \
		-L$(SRCROOT)/bof -L$(SRCROOT)/common/bbs -L$(SRCROOT)/common/sys \
		-L$(SRCROOT)/common/osdep -lbof_gateway -lcmbbs -lcmsys -losdep $(LDLIBS)

test: libs $(SHIM_TEST)
	./$(SHIM_TEST)
	$(MAKE) -C $(SRCROOT)/site/read test
	$(DEPS); $(GO_ENV) go test ./...
	$(DEPS); cd $(ABS_SRCROOT)/bof && $(GO_ENV) go test ./service/bof/...

install: all
	install -d $(BBSHOME)/bin/ $(BBSHOME)/etc/
	install -c -m 755 bof.svc bof.ctl $(BBSHOME)/bin/
	[ -f $(BBSHOME)/etc/bof.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/bof.svc.conf $(BBSHOME)/etc/bof.svc.conf

clean:
	rm -rf bof.svc bof.ctl $(SHIM_TEST) $(CLEANOBJS)

-include $(DEPFILES)
