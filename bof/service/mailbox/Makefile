SRCROOT?=	../../..
include $(SRCROOT)/pttbbs.mk

GO_LDFLAGS=	-ldflags "-X main.defaultBBSHome=$(BBSHOME)"

.PHONY: all test install clean mailbox.svc mailbox.ctl

# Standalone bof builds; service/mailbox installs the site binaries.
all: mailbox.svc mailbox.ctl

mailbox.svc:
	go build $(GO_LDFLAGS) -o mailbox.svc .

mailbox.ctl:
	go build $(GO_LDFLAGS) -o mailbox.ctl ./cmd/mailbox.ctl

test:
	go test ./...

install:

clean:
	rm -f mailbox.svc mailbox.ctl
