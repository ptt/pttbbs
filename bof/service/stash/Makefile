SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean stash.svc

all: stash.svc

stash.svc:
	go build $(GO_LDFLAGS) -o stash.svc .

test:
	go test ./...

install: all
	install -d $(BBSHOME)/bin/
	install -c -m 755 stash.svc $(BBSHOME)/bin/

clean:
	rm -f stash.svc
