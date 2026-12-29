SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean person.svc person.ctl

# Standalone bof builds; service/person installs the site binaries.
all: person.svc person.ctl

person.svc:
	go build $(GO_LDFLAGS) -o person.svc .

person.ctl:
	go build $(GO_LDFLAGS) -o person.ctl ./cmd/person.ctl

test:
	go test ./...

install:

clean:
	rm -f person.svc person.ctl
