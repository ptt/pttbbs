SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean nest.svc nest.ctl

# Standalone bof builds; service/nest installs the site binaries.
all: nest.svc nest.ctl

nest.svc:
	go build $(GO_LDFLAGS) -o nest.svc .

nest.ctl:
	go build $(GO_LDFLAGS) -o nest.ctl ./cmd/nest.ctl

test:
	go test ./...

install:

clean:
	rm -f nest.svc nest.ctl
