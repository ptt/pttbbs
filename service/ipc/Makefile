SRCROOT?=	../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)

GO_ENV=	CC="$(CC)" CGO_LDFLAGS_ALLOW="-Wl,--gc-sections" CGO_CFLAGS="$(CGO_OS_CFLAGS) -I$(ABS_SRCROOT)/include -I$(ABS_SRCROOT)/bof/include -I$(ABS_SRCROOT)/site/include -DBBSHOME=\"$(BBSHOME)\" -DPTT_CGO_DEPS=$(CGO_DEPS_HASH)" CGO_LDFLAGS="-Wl,--gc-sections -L$(ABS_SRCROOT)/common/bbs -lcmbbs -L$(ABS_SRCROOT)/common/sys -lcmsys -L$(ABS_SRCROOT)/common/osdep -losdep"

.PHONY: all test install clean ipc.svc ipc.ctl test/test_ipc_c_client

all: ipc.svc ipc.ctl test/test_ipc_c_client

ipc.svc:
	$(GO_ENV) go build -o ipc.svc .

ipc.ctl:
	$(GO_ENV) go build -o ipc.ctl ./cmd/ipc.ctl

# The C client: its object and .d go to $(OBJDIR), as the C programs'.
$(OBJDIR)/test/test_ipc_c_client.o: CFLAGS += -Wno-invalid-source-encoding \
	-I$(ABS_SRCROOT)/common/bbs

test/test_ipc_c_client: $(OBJDIR)/test/test_ipc_c_client.o
	$(CC) $(CFLAGS) $< -o $@ -L$(ABS_SRCROOT)/common/bbs -L$(ABS_SRCROOT)/common/sys -L$(ABS_SRCROOT)/common/osdep -lcmbbs -lcmsys -losdep -lrt -pthread

test: ipc.svc ipc.ctl test/test_ipc_c_client
	$(GO_ENV) go test -v ./...
	@echo "Running C client & daemon integration test..."
	@# An ipc.svc of its own: that of the site keeps messages for a minute.
	@HOME_=$$(mktemp -d) ; mkdir $$HOME_/run $$HOME_/log ; \
	BBSHOME=$$HOME_ ./ipc.svc -D -v > $$HOME_/log/test.log 2>&1 & \
	PID=$$! ; \
	sleep 1 ; \
	./test/test_ipc_c_client $$HOME_/run ; \
	RES=$$? ; \
	[ $$RES = 0 ] || cat $$HOME_/log/test.log ; \
	kill $$PID 2>/dev/null ; \
	wait $$PID 2>/dev/null ; \
	rm -rf $$HOME_ ; \
	exit $$RES

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 ipc.svc $(BBSHOME)/bin/
	install -c -m 755 ipc.ctl $(BBSHOME)/bin/

clean:
	rm -rf $(CLEANOBJS) ipc.svc ipc.ctl test/test_ipc_c_client

-include $(DEPFILES)
