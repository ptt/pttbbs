SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

ABS_SRCROOT:=	$(shell cd $(SRCROOT) && pwd)
GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean poll.svc poll.ctl

all: poll.svc poll.ctl

poll.svc:
	go build $(GO_LDFLAGS) -o poll.svc .

poll.ctl:
	go build $(GO_LDFLAGS) -o poll.ctl ./cmd/poll.ctl

# The C client (bof/client/pollsvc.c), run against poll.svc.
test/test_pollsvc_c_client: $(OBJDIR)/test/test_pollsvc_c_client.o $(ABS_SRCROOT)/common/bbs/libcmbbs.a
	$(CC) $(CFLAGS) $< -o $@ \
		-L$(ABS_SRCROOT)/common/bbs -L$(ABS_SRCROOT)/common/sys \
		-L$(ABS_SRCROOT)/common/osdep -lcmbbs -lcmsys -losdep $(LDLIBS)

test: poll.svc test/test_pollsvc_c_client
	go test ./...
	cd $(ABS_SRCROOT)/bof && go test ./service/poll/...
	@d=$$(mktemp -d); \
	./poll.svc -D -bbshome $$d -conf none > $$d/poll.log 2>&1 & pid=$$!; \
	for i in 1 2 3 4 5 6 7 8 9 10; do [ -S $$d/run/poll.svc.sock ] && break; sleep 0.2; done; \
	./test/test_pollsvc_c_client $$d/run/poll.svc.sock; res=$$?; \
	kill $$pid; wait $$pid 2>/dev/null; \
	[ $$res = 0 ] || cat $$d/poll.log; rm -rf $$d; exit $$res

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 poll.svc $(BBSHOME)/bin/
	install -c -m 755 poll.ctl $(BBSHOME)/bin/
	install -d $(BBSHOME)/etc/
	[ -f $(BBSHOME)/etc/poll.svc.conf ] || install -c -m 644 $(SRCROOT)/sample/etc/poll.svc.conf $(BBSHOME)/etc/poll.svc.conf

clean:
	rm -rf $(CLEANOBJS) poll.svc poll.ctl test/test_pollsvc_c_client

-include $(DEPFILES)
